// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

// A standby is a preloaded adapter for the Space's default ACP executor:
// process started, initialize done and auth status known, so a new
// conversation only needs session/new. One per (Space, default profile, home
// scope, mount): the whole workspace always while the profile is the default,
// plus the two most recently entered projects. Any member's new conversation
// adopts it; adoption binds the conversation, MCP grant, actor and system
// prompt exactly as a fresh start would.

type acpStandbyStartKey struct{}

const (
	acpStandbyLabel         = "zakura.acp-standby"
	acpStandbySessionPrefix = "acp-standby-"
	acpStandbyProjects      = 2
)

// Restart backoff for a standby that failed or exited (variables for tests).
var (
	acpStandbyMinBackoff  = 5 * time.Second
	acpStandbyMaxBackoff  = 10 * time.Minute
	acpStandbyStableAfter = time.Minute
)

// Reasons for state "unavailable" (a fixed set for the composer).
const (
	acpStandbyLoginRequired      = "login_required"
	acpStandbyNodeOffline        = "node_offline"
	acpStandbyImageNotReady      = "image_not_ready"
	acpStandbyProfileUnavailable = "profile_unavailable"
	acpStandbyCapacity           = "capacity"
	acpStandbyStartFailed        = "start_failed"
)

type acpStandbyKey struct{ tenant, space, profile, actor, project string }

type acpStandby struct {
	key        acpStandbyKey
	node       string
	rt         *acpLiveRuntime
	state      string // starting | ready | unavailable
	reason     string
	failures   int
	generation int
	timer      *time.Timer
	cancel     context.CancelFunc
	readyAt    time.Time
	lastUsed   time.Time
	agent      string
	// The running start: flight lets a credential change stop it at a safe
	// point (cancel only before remote effects), runDone closes when it has
	// unwound, and startErr keeps its outcome for the drain.
	flight   *acpRuntimeStart
	runDone  chan struct{}
	startErr error
	started  *acpLiveRuntime // what the start launched, also when it was discarded
	sid      string          // session ID of the running start
}

type acpStandbyPool struct {
	m          *acpRuntimeManager
	mu         sync.Mutex
	items      map[acpStandbyKey]*acpStandby
	projects   map[string][]string // tenant\x00space -> recently entered projects, newest first
	perNode    int
	stopped    bool
	paused     map[acpProfileKey]int // credential changes in progress: no starts
	reclaiming map[string]int        // Space -> drafts being returned to the pool
	// work counts starts and closes that still talk to a runner; closeAll
	// waits for them so nothing outlives shutdown. Add only under mu while
	// not stopped (see track).
	work sync.WaitGroup
}

// track registers pool work that closeAll must wait for. It fails once the
// pool is stopped.
func (p *acpStandbyPool) track() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.trackLocked()
}

func (p *acpStandbyPool) trackLocked() bool {
	if p.stopped {
		return false
	}
	p.work.Add(1)
	return true
}

func (m *acpRuntimeManager) standbys() *acpStandbyPool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.standby == nil {
		limit, _ := strconv.Atoi(os.Getenv("ZAKURA_ACP_STANDBY_PER_NODE"))
		if limit <= 0 {
			limit = 16
		}
		m.standby = &acpStandbyPool{m: m, items: map[acpStandbyKey]*acpStandby{}, projects: map[string][]string{}, perNode: limit}
	}
	return m.standby
}

func (p *acpStandbyPool) runtimes() []*acpLiveRuntime {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []*acpLiveRuntime{}
	for _, e := range p.items {
		if e.rt != nil {
			out = append(out, e.rt)
		}
	}
	return out
}

func acpStandbyBackoff(failures int) time.Duration {
	d := acpStandbyMinBackoff
	for i := 1; i < failures && d < acpStandbyMaxBackoff; i++ {
		d *= 2
	}
	return min(d, acpStandbyMaxBackoff)
}

// spaceDefault is the Space's default ACP profile, or "" (Zakura, unset,
// disabled or not configured).
func (h *handler) spaceDefaultACP(ctx context.Context, tenant, space string) (string, string, error) {
	_, raw, err := h.acpSpace(ctx, tenant, "", space)
	if err != nil {
		return "", "", err
	}
	cfg := parseACPConfig(acpMap(raw))
	def := strings.TrimSpace(cfg.DefaultRuntime)
	if def == "" || def == acpZakuraRuntimeID {
		return "", "", nil
	}
	setup, ok := cfg.Agents[def]
	if !ok || !setup.Enabled {
		return "", "", nil
	}
	var agent string
	if err := h.deps.Gorm.WithContext(ctx).Table("agents").Select("id").Where("tenant_id=? AND space_id=?", tenant, space).Order("created_at,id").Limit(1).Scan(&agent).Error; err != nil {
		return "", "", err
	}
	if agent == "" {
		return "", "", nil
	}
	return def, agent, nil
}

// ensure makes sure the standby for (Space default, mount) exists. It never
// blocks on the adapter: the caller gets the current state.
func (p *acpStandbyPool) ensure(ctx context.Context, tenant, space, project string) map[string]any {
	h := p.m.h
	def, agent, err := h.spaceDefaultACP(ctx, tenant, space)
	if err != nil || def == "" {
		p.closeSpace(tenant, space, "")
		return map[string]any{"state": "none"}
	}
	p.closeSpace(tenant, space, def) // the default changed away from these
	key := acpStandbyKey{tenant: tenant, space: space, profile: def, actor: acpSpaceHomeActor(space), project: project}
	var evicted []*acpStandby
	p.mu.Lock()
	if p.stopped {
		p.mu.Unlock()
		return map[string]any{"profileId": def, "state": "unavailable", "reason": acpStandbyStartFailed}
	}
	if project != "" {
		space := tenant + "\x00" + space
		recent := []string{project}
		for _, other := range p.projects[space] {
			if other != project {
				recent = append(recent, other)
			}
		}
		for _, old := range recent[min(len(recent), acpStandbyProjects):] {
			if e := p.items[acpStandbyKey{tenant: tenant, space: key.space, profile: def, actor: key.actor, project: old}]; e != nil {
				evicted = append(evicted, p.removeLocked(e))
			}
		}
		p.projects[space] = recent[:min(len(recent), acpStandbyProjects)]
	}
	e := p.items[key]
	if e == nil {
		e = &acpStandby{key: key, state: "starting"}
		p.items[key] = e
		p.startLocked(e, agent)
	} else if e.rt == nil && e.cancel == nil && e.timer == nil && e.reason != acpStandbyLoginRequired && e.reason != acpStandbyProfileUnavailable &&
		(e.reason != acpStandbyCapacity || p.countLocked(e.node) <= p.perNode) {
		p.startLocked(e, agent)
	}
	e.lastUsed = time.Now()
	view := p.viewLocked(e)
	p.mu.Unlock()
	p.closeEntries(evicted)
	return view
}

func (p *acpStandbyPool) viewLocked(e *acpStandby) map[string]any {
	out := map[string]any{"profileId": e.key.profile, "state": e.state}
	if e.reason != "" && e.state == "unavailable" {
		out["reason"] = e.reason
	}
	if e.rt != nil {
		snap := e.rt.snapshot()
		for _, key := range []string{"authStatus", "models", "reasoning", "speed", "modes"} {
			if value, ok := snap[key]; ok {
				out[key] = value
			}
		}
	}
	return out
}

// startLocked launches (or relaunches) a standby. The caller holds p.mu.
func (p *acpStandbyPool) startLocked(e *acpStandby, agent string) {
	e.generation++
	gen := e.generation
	e.agent = agent
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
	if p.paused[acpProfileKey{e.key.tenant, e.key.space, e.key.profile}] > 0 {
		// resume starts it once the credential change is done.
		e.cancel, e.flight, e.state, e.reason = nil, nil, "starting", ""
		return
	}
	if !p.trackLocked() {
		e.cancel, e.state, e.reason = nil, "unavailable", acpStandbyStartFailed
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(p.m.h.deps.RunContext()), computerImagePullTimeout)
	flight := &acpRuntimeStart{done: make(chan struct{}), cancel: cancel, tenantID: e.key.tenant, spaceID: e.key.space, profileID: e.key.profile}
	flight.preEffect.Store(true)
	done := make(chan struct{})
	e.cancel, e.flight, e.runDone, e.startErr, e.started, e.state, e.reason = cancel, flight, done, nil, nil, "starting", ""
	go p.run(ctx, cancel, e, gen, agent, flight, done)
}

// stopStartLocked stops a running start at its next safe point. Like a
// deleted conversation, it is cancelled only before any remote effect: a
// cancelled handshake would leave the profile's cleanup unconfirmed.
func stopStartLocked(e *acpStandby) {
	if e.flight != nil {
		e.flight.deleted.Store(true)
		if e.flight.preEffect.Load() && e.cancel != nil {
			e.cancel()
		}
	} else if e.cancel != nil {
		e.cancel()
	}
	e.cancel = nil
}

func (p *acpStandbyPool) run(ctx context.Context, cancel context.CancelFunc, e *acpStandby, gen int, agent string, flight *acpRuntimeStart, done chan struct{}) {
	defer p.work.Done()
	defer close(done)
	defer cancel()
	m, h := p.m, p.m.h
	key := e.key
	fail := func(err error, reason string, retry bool) {
		p.mu.Lock()
		defer p.mu.Unlock()
		if e.generation != gen || p.items[key] != e {
			return
		}
		e.cancel, e.state, e.reason = nil, "unavailable", reason
		e.failures++
		if retry && !p.stopped {
			delay := acpStandbyBackoff(e.failures)
			e.timer = time.AfterFunc(delay, func() {
				p.mu.Lock()
				defer p.mu.Unlock()
				if p.items[key] == e && e.generation == gen && e.rt == nil {
					e.timer = nil
					p.startLocked(e, agent)
				}
			})
		}
		slog.Warn("ACP standby start failed", "space", key.space, "profile", key.profile, "project", key.project, "failures", e.failures, "retry", retry, "error", err)
	}
	exec, err := resolveACPHost(ctx, h, key.tenant, agent, "")
	if err == nil {
		_, err = h.hub.get(exec.nodeID)
	}
	if err != nil {
		fail(err, acpStandbyNodeOffline, true)
		return
	}
	if !p.admit(e, exec.nodeID) {
		fail(errors.New("ACP standby cap reached on this runner node"), acpStandbyCapacity, false)
		return
	}
	profile, err := h.acpProfile(ctx, key.tenant, agent, key.profile)
	if err != nil {
		fail(err, acpStandbyProfileUnavailable, false) // a settings save retries
		return
	}
	if h.acpInteractiveLoginActive(ctx, key.tenant, key.space, key.profile) {
		// A member is signing in (device code). Starting now would race the
		// login for the profile lock and poll it in the user's place; the
		// login's end restarts this standby.
		p.mu.Lock()
		if e.generation == gen && p.items[key] == e {
			e.cancel, e.state, e.reason = nil, "unavailable", acpStandbyLoginRequired
		}
		p.mu.Unlock()
		return
	}
	sid := acpStandbySessionPrefix + h.store.id()
	p.mu.Lock()
	e.sid = sid
	p.mu.Unlock()
	sess := Session{ID: sid, AgentID: agent, Kind: "acp", Status: "active", Origin: raw(map[string]any{"runtime": "acp", "acpProfileId": key.profile})}
	if key.project != "" {
		sess.Project = &key.project
	}
	rt, err := m.startTracked(context.WithValue(ctx, acpStandbyStartKey{}, true), key.tenant, agent, sid, key.profile, "", sess, profile, flight)
	p.mu.Lock()
	e.startErr, e.started = err, rt
	p.mu.Unlock()
	if err != nil {
		if rt != nil {
			_ = rt.close(err)
		}
		reason := acpStandbyStartFailed
		switch acpStartFailure(err).code {
		case acpAuthCodeNodeOffline:
			reason = acpStandbyNodeOffline
		case acpCodeImageNotReady:
			reason = acpStandbyImageNotReady
		case acpCodeProfileInvalid, acpCodeDisabled, acpCodeProfileNotFound:
			reason = acpStandbyProfileUnavailable
		}
		fail(err, reason, reason != acpStandbyProfileUnavailable)
		return
	}
	p.mu.Lock()
	if e.generation != gen || p.items[key] != e || p.stopped {
		p.mu.Unlock()
		_ = rt.close(nil)
		return
	}
	e.rt, e.cancel, e.readyAt, e.node = rt, nil, time.Now(), exec.nodeID
	e.state, e.reason = "ready", ""
	if status, _ := rt.snapshot()["authStatus"].(map[string]any); status["state"] == "unauthenticated" {
		// Stays up so the composer can show 去登录 at once; a login restarts it.
		e.state, e.reason = "unavailable", acpStandbyLoginRequired
	}
	count, state := p.countLocked(exec.nodeID), e.state
	p.mu.Unlock()
	slog.Info("ACP standby ready", "space", key.space, "profile", key.profile, "project", key.project, "state", state, "node", exec.nodeID, "standbysOnNode", count)
	go p.watch(e, rt, gen, agent)
}

// admit enforces the per-node safety cap, evicting the least recently used
// standby on that node when needed.
func (p *acpStandbyPool) admit(e *acpStandby, node string) bool {
	p.mu.Lock()
	e.node = node
	var victim *acpStandby
	if p.countLocked(node) > p.perNode {
		for _, other := range p.items {
			if other != e && other.node == node && (victim == nil || other.lastUsed.Before(victim.lastUsed)) {
				victim = other
			}
		}
		if victim != nil {
			victim = p.removeLocked(victim)
		}
	}
	over := p.countLocked(node) > p.perNode
	p.mu.Unlock()
	if victim != nil || over {
		slog.Warn("ACP standby cap reached", "node", node, "cap", p.perNode, "evicted", victim != nil)
	}
	if victim != nil {
		p.closeEntries([]*acpStandby{victim})
	}
	return !over
}

func (p *acpStandbyPool) countLocked(node string) int {
	n := 0
	for _, e := range p.items {
		if e.node == node {
			n++
		}
	}
	return n
}

// watch restarts a standby that died, with backoff; a crash soon after start
// counts as another failure so it never loops hot.
func (p *acpStandbyPool) watch(e *acpStandby, rt *acpLiveRuntime, gen int, agent string) {
	<-rt.done
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.items[e.key] != e || e.rt != rt || e.generation != gen || p.stopped {
		return // adopted, recycled or stopped
	}
	e.rt = nil
	if time.Since(e.readyAt) < acpStandbyStableAfter {
		e.failures++
	} else {
		e.failures = 1
	}
	e.state, e.reason = "starting", ""
	if !rt.runner.online() {
		e.state, e.reason = "unavailable", acpStandbyNodeOffline
	}
	delay := acpStandbyBackoff(e.failures)
	slog.Warn("ACP standby exited; restarting", "space", e.key.space, "profile", e.key.profile, "failures", e.failures, "after", delay)
	e.timer = time.AfterFunc(delay, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.items[e.key] == e && e.generation == gen && e.rt == nil && !p.stopped {
			e.timer = nil
			p.startLocked(e, agent)
		}
	})
}

// take hands a live standby to a new conversation and starts a replacement.
func (p *acpStandbyPool) take(key acpStandbyKey, agent string) *acpLiveRuntime {
	p.mu.Lock()
	defer p.mu.Unlock()
	e := p.items[key]
	if e == nil || e.rt == nil || e.rt.isClosed() || e.rt.retiring.Load() {
		return nil
	}
	rt := e.rt
	e.rt = nil
	e.lastUsed = time.Now()
	p.startLocked(e, agent) // refill right away
	return rt
}

func (p *acpStandbyPool) hasLive(key acpStandbyKey) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	e := p.items[key]
	return e != nil && e.rt != nil && !e.rt.isClosed()
}

// put returns an idle runtime to the pool. It is refused when the slot
// already has a live or starting standby.
func (p *acpStandbyPool) put(key acpStandbyKey, rt *acpLiveRuntime, agent string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped {
		return false
	}
	e := p.items[key]
	if e == nil {
		e = &acpStandby{key: key}
		p.items[key] = e
	}
	if e.rt != nil {
		return false
	}
	stopStartLocked(e) // the reclaimed one is ready now
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
	e.generation++
	e.rt, e.state, e.reason, e.readyAt, e.lastUsed = rt, "ready", "", time.Now(), time.Now()
	if rt.runner != nil {
		e.node = rt.runner.nodeID
	}
	go p.watch(e, rt, e.generation, agent)
	return true
}

// removeLocked drops an entry and returns it for closing outside the lock.
func (p *acpStandbyPool) removeLocked(e *acpStandby) *acpStandby {
	delete(p.items, e.key)
	e.generation++
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
	stopStartLocked(e)
	return e
}

func (p *acpStandbyPool) closeEntries(entries []*acpStandby) {
	for _, e := range entries {
		if e != nil && e.rt != nil {
			rt := e.rt
			e.rt = nil
			if !p.track() {
				_ = rt.close(errors.New("ACP adapter closed"))
				continue
			}
			go func() {
				defer p.work.Done()
				_ = rt.close(errors.New("ACP adapter closed"))
			}()
		}
	}
}

// closeSpace drops a Space's standbys whose profile is not keep.
func (p *acpStandbyPool) closeSpace(tenant, space, keep string) {
	p.mu.Lock()
	var gone []*acpStandby
	for _, e := range p.items {
		if e.key.tenant == tenant && e.key.space == space && e.key.profile != keep {
			gone = append(gone, p.removeLocked(e))
		}
	}
	p.mu.Unlock()
	p.closeEntries(gone)
}

// closeProfiles stops standbys before their credentials or launch settings
// change (called by drainProfiles). restartProfiles brings them back after.
func (p *acpStandbyPool) closeProfiles(keys map[acpProfileKey]bool) []acpStandbyKey {
	p.mu.Lock()
	var gone []*acpStandby
	var restart []acpStandbyKey
	for _, e := range p.items {
		if keys[acpProfileKey{e.key.tenant, e.key.space, e.key.profile}] {
			restart = append(restart, e.key)
			gone = append(gone, p.removeLocked(e))
		}
	}
	p.mu.Unlock()
	p.closeEntries(gone)
	return restart
}

// pause holds off standby starts for profiles whose credentials are about to
// change; resume starts the ones that were held off.
func (p *acpStandbyPool) pause(keys map[acpProfileKey]bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.paused == nil {
		p.paused = map[acpProfileKey]int{}
	}
	for k := range keys {
		p.paused[k]++
	}
}

func (p *acpStandbyPool) resume(keys map[acpProfileKey]bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for k := range keys {
		if p.paused[k]--; p.paused[k] <= 0 {
			delete(p.paused, k)
		}
	}
	for _, e := range p.items {
		k := acpProfileKey{e.key.tenant, e.key.space, e.key.profile}
		if keys[k] && p.paused[k] == 0 && e.rt == nil && e.cancel == nil && e.timer == nil && e.state == "starting" && e.agent != "" {
			p.startLocked(e, e.agent)
		}
	}
}

// stopProfiles stops the standbys of profiles whose credentials are about to
// change and waits (bounded by ctx) until each is gone: a live one closed, a
// starting one unwound with its process closed. It returns the slots to
// restart afterwards, and errACPCleanupUnconfirmed when a cleanup was not
// confirmed.
func (p *acpStandbyPool) stopProfiles(ctx context.Context, keys map[acpProfileKey]bool) ([]acpStandbyKey, error) {
	type stopping struct {
		e    *acpStandby
		live *acpLiveRuntime
		done chan struct{}
	}
	p.mu.Lock()
	var gone []stopping
	var restart []acpStandbyKey
	for _, e := range p.items {
		if keys[acpProfileKey{e.key.tenant, e.key.space, e.key.profile}] {
			restart = append(restart, e.key)
			p.removeLocked(e)
			gone = append(gone, stopping{e, e.rt, e.runDone})
			e.rt = nil
		}
	}
	p.mu.Unlock()
	results := make(chan error, len(gone))
	for _, s := range gone {
		go func() {
			if s.done != nil {
				select {
				case <-s.done:
				case <-ctx.Done():
					results <- ctx.Err()
					return
				}
			}
			p.mu.Lock()
			startErr, started := s.e.startErr, s.e.started
			p.mu.Unlock()
			var err error
			if s.live != nil {
				err = s.live.close(nil)
			}
			if started != nil && started != s.live {
				err = errors.Join(err, started.close(nil))
			}
			var stopped acpStartStoppedError
			if started == nil && startErr != nil && !errors.As(startErr, &stopped) {
				err = errors.Join(err, errACPCleanupUnconfirmed)
			}
			results <- err
		}()
	}
	var err error
	for range gone {
		err = errors.Join(err, <-results)
	}
	if err != nil && !errors.Is(err, errACPCleanupUnconfirmed) && ctx.Err() == nil {
		err = errors.Join(errACPCleanupUnconfirmed, err)
	}
	return restart, err
}

func (p *acpStandbyPool) restart(keys []acpStandbyKey) {
	if len(keys) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(p.m.h.deps.RunContext(), 10*time.Second)
	defer cancel()
	for _, k := range keys {
		p.ensure(ctx, k.tenant, k.space, k.project)
	}
}

// loginChanged restarts standbys of a profile after its Space login changed.
func (p *acpStandbyPool) loginChanged(tenant, space, profile string) {
	keys := p.closeProfiles(map[acpProfileKey]bool{{tenant, space, profile}: true})
	if len(keys) == 0 {
		keys = []acpStandbyKey{{tenant: tenant, space: space, profile: profile, actor: acpSpaceHomeActor(space)}}
	}
	go p.restart(keys)
}

// spaceChanged reconciles a Space after its ACP settings were saved: a new
// default is preloaded, an old one stopped, a reconfigured one recycled.
func (p *acpStandbyPool) spaceChanged(tenant, space string) {
	ctx, cancel := context.WithTimeout(p.m.h.deps.RunContext(), 10*time.Second)
	defer cancel()
	def, agent, err := p.m.h.spaceDefaultACP(ctx, tenant, space)
	if err != nil || def == "" {
		p.closeSpace(tenant, space, "")
		return
	}
	profile, err := p.m.h.acpProfile(ctx, tenant, agent, def)
	var stale []*acpStandby
	var keys []acpStandbyKey
	p.mu.Lock()
	for _, e := range p.items {
		if e.key.tenant != tenant || e.key.space != space || e.key.profile != def {
			continue
		}
		keys = append(keys, e.key)
		if err != nil || e.rt != nil && !acpStandbyMatches(e.rt, profile) {
			stale = append(stale, p.removeLocked(e))
		}
	}
	p.mu.Unlock()
	p.closeEntries(stale)
	p.closeSpace(tenant, space, def)
	p.ensure(ctx, tenant, space, "")
	for _, k := range keys {
		if k.project != "" {
			p.ensure(ctx, tenant, space, k.project)
		}
	}
}

func acpStandbyMatches(rt *acpLiveRuntime, profile map[string]any) bool {
	image, _ := profile["image"].(string)
	if image != rt.adapterImage {
		return false
	}
	return acpLaunchFingerprint == nil || acpLaunchFingerprint(profile) == rt.launchFingerprint
}

func (p *acpStandbyPool) closeAll() {
	p.mu.Lock()
	p.stopped = true
	var gone []*acpStandby
	for _, e := range p.items {
		gone = append(gone, p.removeLocked(e))
	}
	p.mu.Unlock()
	for _, e := range gone {
		if e.rt != nil {
			_ = e.rt.close(errors.New("server shutting down"))
		}
	}
	// Cancelled starts close what they launched; wait so no runner call
	// outlives shutdown.
	done := make(chan struct{})
	go func() { p.work.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		slog.Warn("ACP standby shutdown timed out; orphan sweep removes leftovers on the next connect")
	}
}

// runnerConnected confirms the cleanup of earlier server instances on the
// node (their ACP containers are removed and the quarantine they left is
// lifted), then preloads the Spaces bound to it.
func (p *acpStandbyPool) runnerConnected(runner *runnerSession) {
	h := p.m.h
	p.m.mu.Lock()
	if p.m.connectedAt == nil {
		p.m.connectedAt = map[string]int64{}
	}
	p.m.connectedAt[runner.nodeID] = h.store.now().UnixMilli()
	p.m.mu.Unlock()
	ctx, cancel := context.WithTimeout(h.deps.RunContext(), 2*time.Minute)
	defer cancel()
	var caps struct {
		Docker bool `json:"docker"`
	}
	if info := runner.info.Load(); info != nil {
		_ = json.Unmarshal(info.Capabilities, &caps)
	}
	// A node without Docker has no ACP containers; its earlier streams ended
	// with the old connection.
	left := map[string]bool{}
	if caps.Docker {
		var err error
		if left, err = p.m.sweepACPContainers(ctx, runner, "", true); err != nil {
			slog.Warn("ACP orphan sweep failed", "node", runner.nodeID, "error", err)
			return
		}
	}
	var spaces []struct {
		ID       string `gorm:"column:id"`
		TenantID string `gorm:"column:tenant_id"`
	}
	if err := h.deps.Gorm.WithContext(ctx).Table("spaces").Select("id,tenant_id").Where("runtime_node_id=?", runner.nodeID).Find(&spaces).Error; err != nil {
		return
	}
	for _, s := range spaces {
		if !left[s.ID] {
			p.m.forgetConfirmedClosed(runner.nodeID, s.ID)
			p.m.clearACPCleanupQuarantine(ctx, s.TenantID, s.ID, true)
		}
	}
	for _, s := range spaces {
		p.ensure(ctx, s.TenantID, s.ID, "")
	}
}

// adoptStandby binds a matching standby to a starting conversation: same
// checks and effects as the tail of startTracked (lease, pin, auth lock,
// session/new with the MCP grant, actor and system prompt of this user and
// session). It returns (nil, nil) when there is nothing to adopt.
func (m *acpRuntimeManager) adoptStandby(ctx context.Context, tenantID, agentID, sid, profileID, previous string, sess Session, profile map[string]any) (*acpLiveRuntime, error) {
	setupOpts := readACPSetup(sess)
	if len(setupOpts.Projects) > 0 {
		return nil, nil
	}
	if strings.HasPrefix(sid, acpTaskPrefix) || strings.HasPrefix(sid, acpStandbySessionPrefix) {
		return nil, nil
	}
	agent, err := m.h.store.GetAgent(ctx, tenantID, agentID)
	if err != nil {
		return nil, nil
	}
	key := acpStandbyKey{tenant: tenantID, space: agent.SpaceID, profile: profileID, actor: acpSpaceHomeActor(agent.SpaceID), project: acpSessionProject(sess)}
	pool := m.standbys()
	rt := pool.take(key, agentID)
	if rt == nil {
		return nil, nil
	}
	discard := func() (*acpLiveRuntime, error) {
		_ = rt.close(nil)
		return nil, nil
	}
	if !acpStandbyMatches(rt, profile) || rt.spaceID != agent.SpaceID || rt.profileID != profileID {
		return discard() // reconfigured since: start fresh
	}
	lease, err := m.acquireACPStartLease(ctx, tenantID, agent.SpaceID)
	if err != nil {
		_ = rt.close(nil)
		return nil, err
	}
	defer lease.release()
	ctx = context.WithValue(ctx, workspaceRequestTargetKey{}, lease.Space)
	exec, err := resolveACPHost(ctx, m.h, tenantID, agentID, sid)
	if err != nil || exec.spaceID != rt.spaceID || exec.nodeID != rt.runner.nodeID || exec.computer.ID != rt.computerID {
		return discard()
	}
	if b := rt.homeBinding; b != nil && b.actor != acpSpaceHomeActor(agent.SpaceID) {
		return discard()
	}
	if err := lease.check(ctx); err != nil {
		_ = rt.close(nil)
		return nil, err
	}
	if exec.workspace != nil {
		if err := m.h.pinACPSessionWorkspace(ctx, lease, agentID, sid, exec); err != nil {
			_ = rt.close(nil)
			return nil, err
		}
	}
	// The standby already prepared its files under the profile auth lock.
	// session/new on an initialized process writes no Zakura-managed
	// credentials (the CLI may refresh its own token, as on any prompt), and
	// this start is registered in m.starting, so a login or logout drain
	// cannot run concurrently. Only publishing a fresh non-native home needs
	// the lock, so adoption never waits for another standby's start.
	authToken := ""
	if b := rt.homeBinding; b != nil && b.candidate && !b.native {
		authToken = m.h.store.id()
		if err := m.h.acquireACPTransientAuthLock(ctx, tenantID, exec.spaceID, profileID, "protocol", authToken, workspaceLeaseDuration, exec); err != nil {
			_ = rt.close(nil)
			return nil, err
		}
		defer func() {
			release, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = m.h.releaseACPAuthLock(release, tenantID, exec.spaceID, profileID, authToken)
		}()
		var finishOwner func()
		ctx, finishOwner, err = m.h.watchACPAuthOwner(ctx, acpProfileKey{tenantID, exec.spaceID, profileID}, authToken)
		if err != nil {
			_ = rt.close(nil)
			return nil, err
		}
		defer finishOwner()
	}
	if err := lease.bindSharedProfile(ctx, profileID); err != nil {
		_ = rt.close(nil)
		return nil, err
	}
	// Bind the conversation and the adopting user.
	var saved struct {
		Runtime struct {
			HistoryWarning string `json:"historyWarning"`
			MCPWarning     string `json:"mcpWarning"`
		} `json:"acpRuntimeState"`
	}
	_ = json.Unmarshal(sess.Origin, &saved)
	rt.mu.Lock()
	rt.sid, rt.agentID = sid, agentID
	rt.state["sessionId"] = sid
	rt.state["state"], rt.state["adopted"] = "starting", true
	rt.userID = ""
	if sess.CreatedByUserID != nil {
		rt.userID = *sess.CreatedByUserID
	}
	rt.previousSessionID, rt.preferredModel = previous, acpSessionPreferredModel(sess)
	rt.initialOptions = setupOpts.Initial
	rt.pendingSwitch = acpPendingProjectSwitch(sess)
	rt.previousMCPWarning = saved.Runtime.MCPWarning
	if saved.Runtime.HistoryWarning == acpHistoryLostNotice {
		rt.state["historyWarning"] = acpHistoryLostNotice
	}
	rt.mcpActor = nil
	if actor, exists := httpx.PrincipalFrom(ctx); exists {
		rt.mcpActor = &actor
	}
	if rt.homeBinding != nil {
		rt.homeBinding.principal = acpHomeActor(ctx, sess)
	}
	rt.mu.Unlock()
	rt.standby.Store(false)
	rt.adopted.Store(true)
	initCtx, cancel := context.WithTimeout(ctx, acpLoginHandshake)
	defer cancel()
	if err := rt.openSession(initCtx); err != nil {
		if !acpAuthRequired(err) {
			_ = rt.close(err)
			return rt, fmt.Errorf("ACP open session: %w", err)
		}
		rt.mu.Lock()
		rt.state["state"], rt.state["authRequired"] = "auth_required", true
		rt.mu.Unlock()
		rt.flagZakuraRouteNotApplied()
	} else {
		rt.restorePreferredModel(initCtx)
	}
	if err := rt.persistSnapshot(context.WithoutCancel(ctx)); err != nil {
		_ = rt.close(err)
		return rt, err
	}
	if b := rt.homeBinding; b != nil && !b.native && b.candidate && authToken != "" && rt.snapshot()["authRequired"] != true {
		if err := m.h.confirmACPHome(ctx, b, authToken); err != nil {
			_ = rt.close(err)
			return rt, err
		}
		b.candidate = false
	}
	return rt, nil
}

// reclaimDraft returns an unused draft's adapter to the standby pool instead
// of stopping it: session/close the unused ACP session, revoke its grant and
// unbind it. It reports whether the runtime was kept.
func (m *acpRuntimeManager) reclaimDraft(tenant, sid string) bool {
	key := tenant + "\x00" + sid
	pool := m.standbys()
	m.mu.Lock()
	rt := m.runtimes[key]
	if rt == nil || m.starting[key] != nil || m.stopped {
		m.mu.Unlock()
		return false
	}
	rt.mu.Lock()
	idle := rt.quietLocked() && len(rt.subagents) == 0
	rt.mu.Unlock()
	if !idle || len(rt.additionalDirectories) > 0 || !rt.closeSupported || rt.prompted.Load() || rt.retiring.Load() || rt.isClosed() || rt.projectSwitching.Load() || strings.HasPrefix(sid, acpTaskPrefix) {
		m.mu.Unlock()
		return false
	}
	// Tracked before leaving m.runtimes: closeAll either still owns rt or
	// waits for this reclaim, which closes rt when the pool refuses it.
	if !pool.track() {
		m.mu.Unlock()
		return false
	}
	defer pool.work.Done()
	pool.mu.Lock()
	if pool.reclaiming == nil {
		pool.reclaiming = map[string]int{}
	}
	pool.reclaiming[rt.spaceID]++
	pool.mu.Unlock()
	defer func() {
		pool.mu.Lock()
		if pool.reclaiming[rt.spaceID]--; pool.reclaiming[rt.spaceID] <= 0 {
			delete(pool.reclaiming, rt.spaceID)
		}
		pool.mu.Unlock()
	}()
	delete(m.runtimes, key)
	m.mu.Unlock()
	agent := rt.agentID
	ctx, cancel := context.WithTimeout(m.h.deps.RunContext(), 10*time.Second)
	defer cancel()
	def, _, err := m.h.spaceDefaultACP(ctx, tenant, rt.spaceID)
	project := acpWorkingDirProject(rt.workingDir)
	slot := acpStandbyKey{tenant: tenant, space: rt.spaceID, profile: rt.profileID, actor: acpSpaceHomeActor(rt.spaceID), project: project}
	if err != nil || def != rt.profileID || (rt.homeBinding != nil && rt.homeBinding.actor != slot.actor) {
		_ = rt.close(nil)
		return true
	}
	rt.closeACPSession(ctx)
	rt.revokeMCPGrant()
	rt.mu.Lock()
	rt.sid = acpStandbySessionPrefix + m.h.store.id()
	rt.acpSessionID, rt.mcpActor, rt.pendingSwitch = "", nil, nil
	rt.initialOptions, rt.remoteSessions, rt.urlElicitations = nil, nil, nil
	rt.toolState, rt.releasedOutput, rt.toolTerminals, rt.plans, rt.compactions = nil, nil, nil, nil, nil
	delete(rt.state, "usage")
	delete(rt.state, "initialConfig")
	rt.state["sessionId"], rt.state["state"] = rt.sid, "standby"
	for _, k := range []string{"acpSessionId", "historyWarning", "mcpWarning", "mcpWarningCode", "error"} {
		delete(rt.state, k)
	}
	rt.mu.Unlock()
	rt.adopted.Store(false)
	rt.standby.Store(true)
	if !pool.put(slot, rt, agent) {
		_ = rt.close(nil)
	}
	return true
}

// postACPStandby: POST /api/agents/{id}/acp/standby {project?}. Cheap and
// idempotent: it reports the Space default executor's preloaded adapter for
// this mount and starts one if missing.
func (h *handler) postACPStandby(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p := principal(r)
	agentID := chi.URLParam(r, "id")
	var body struct {
		Project string `json:"project"`
	}
	if r.ContentLength != 0 && httpx.DecodeJSON(r, &body) != nil {
		writeACPBadRequest(w, errors.New("invalid JSON"))
		return
	}
	project := strings.Trim(body.Project, "/")
	if project != "" && (strings.Contains(project, "..") || strings.ContainsAny(project, "\\\x00")) {
		writeACPBadRequest(w, errors.New("invalid project"))
		return
	}
	agent, err := h.store.GetAgent(r.Context(), p.TenantID, agentID)
	if err != nil || httpx.AuthorizeResource(r.Context(), h.deps, p, agent.SpaceID, agentID) != nil {
		statusErr(w, ErrNotFound)
		return
	}
	if h.acp == nil {
		httpx.JSON(w, 200, map[string]any{"state": "none", "canManage": canManageSpaceACP(p)})
		return
	}
	view := h.acp.standbys().ensure(r.Context(), p.TenantID, agent.SpaceID, project)
	// The first response can race the asynchronous startup probe. Report a
	// known disconnect immediately, even before the standby has backed off.
	if view["state"] == "starting" && h.checkACPNode(r.Context(), p.TenantID, agentID, "") != nil {
		view["state"], view["reason"] = "unavailable", acpStandbyNodeOffline
	}
	view["canManage"] = canManageSpaceACP(p)
	httpx.JSON(w, 200, view)
}

// retryNow starts the Space's standbys that wait out a backoff (a quarantine
// or lock just lifted), with a fresh failure count.
func (p *acpStandbyPool) retryNow(tenant, space string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, e := range p.items {
		if e.key.tenant != tenant || e.key.space != space || e.rt != nil || e.cancel != nil || e.agent == "" {
			continue
		}
		if e.timer == nil && e.reason != acpStandbyLoginRequired && e.reason != acpStandbyStartFailed && e.reason != acpStandbyNodeOffline {
			continue
		}
		e.failures = 0
		p.startLocked(e, e.agent)
	}
}
