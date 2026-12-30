// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

type acpShellEligibility struct {
	enabled bool
	files   [32]byte
}

// A warm slot is an empty, read-only shell. Never share an initialized ACP
// process, a stdin pipe or a writable container layer, even between two tabs
// of the same account. Concurrent active sessions still need distinct PIDs
// and container namespaces. A release prewarms at most one slot per domain.
type acpShellKey struct {
	runner                                              *runnerSession // also fences disconnect/re-enrollment under the same node ID
	tenant, space, agent, profile, image, computer, cwd string
	scope                                               string // mounted workspace subpaths, "" for the whole workspace
	generation                                          int64
	fingerprint                                         [32]byte
}
type acpShell struct {
	key      acpShellKey
	subpaths []string // project-scoped mount; nil mounts the whole workspace
	id, name string
	remote   *remoteWorkspace
	timer    *time.Timer
	expires  time.Time
	parked   time.Time // LRU order: the oldest parked slot is evicted first
}
type acpWarmPool struct {
	mu      sync.Mutex
	limit   int
	ttl     time.Duration
	liveTTL time.Duration
	idle    map[acpShellKey]*acpShell
	stopped bool
}

func newACPWarmPool() *acpWarmPool {
	n, _ := strconv.Atoi(os.Getenv("ZAKURA_ACP_WARM_SLOTS"))
	ttl, err := time.ParseDuration(os.Getenv("ZAKURA_ACP_WARM_TTL"))
	if err != nil || ttl < time.Second {
		ttl = 2 * time.Minute
	}
	liveTTL, err := time.ParseDuration(os.Getenv("ZAKURA_ACP_IDLE_TTL"))
	if err != nil || liveTTL < time.Second {
		liveTTL = 15 * time.Minute
	}
	return &acpWarmPool{liveTTL: liveTTL, limit: min(16, max(0, n)), ttl: min(ttl, 30*time.Minute), idle: map[acpShellKey]*acpShell{}}
}
func (p *acpWarmPool) candidate(ctx context.Context, remote *remoteWorkspace, exec *resolvedExecution, space Space, agent Agent, sess Session, setup acpSetup, imageID, cwd string, env map[string]string, files [32]byte, subpaths ...string) *acpShell {
	// The entrypoint, disposable locations and absence of extra persistent
	// volumes have been tested only for this bundled adapter.
	if p == nil || p.limit == 0 || acpAdapterID(setup.ID) != "codex" || setup.SetupMode != "oauth" || setup.ModelProvider != "native" || acpHasNativeCredentials(setup) ||
		len(setup.Env) > 0 || len(setup.Args) > 0 || setup.Command != "" || setup.PinnedVersion != "" || !strings.HasPrefix(imageID, "sha256:") || len(imageID) != 71 {
		return nil
	}
	if _, err := hex.DecodeString(imageID[7:]); err != nil {
		return nil
	}
	actor, ok := httpx.PrincipalFrom(ctx)
	if !ok || actor.APIKey || actor.OAuth || actor.IsResourceBound() || actor.UserID == "" || actor.SessionID == "" || actor.TenantID == "" ||
		agent.ID != sess.AgentID || agent.SpaceID != space.ID || space.ID != exec.spaceID || remote.runner == nil ||
		actor.TenantID != exec.computer.TenantID || sess.CreatedByUserID == nil || *sess.CreatedByUserID != actor.UserID {
		return nil
	}
	// Fingerprints never leave process memory. No secret-bearing environment
	// or user/session ID is persisted in Docker labels or the sleeper's config.
	b, err := json.Marshal([]any{actor.UserID, actor.SessionID, actor.Role, actor.IsPlatformAdmin, actor.Permissions,
		remote.workspace, setup, env, files, space.Config, agent.Config,
		sess.Project, sess.Model, sess.ModelRouteID, sess.Reasoning,
		strings.HasPrefix(sess.ID, acpTaskPrefix), disabledToolsFromContext(ctx)})
	if err != nil {
		return nil
	}
	return &acpShell{remote: remote, subpaths: subpaths, key: acpShellKey{runner: remote.runner, tenant: actor.TenantID, space: space.ID, agent: sess.AgentID, profile: setup.ID, image: imageID, computer: exec.computer.ID, cwd: cwd, scope: strings.Join(subpaths, "\x00"), generation: space.WorkspaceGeneration, fingerprint: sha256.Sum256(b)}}
}
func (s *acpShell) matches(c acpSidecarContainer) bool {
	return s.owns(c) && c.Status == "running" && c.ACPShellHealthy
}
func (s *acpShell) owns(c acpSidecarContainer) bool {
	k := s.key
	l := c.Labels
	return s.id != "" && c.DockerID == s.id && strings.TrimPrefix(c.Name, "/") == s.name && c.Image == k.image &&
		l["zakura.acp-shell"] == "v1" && l["zakura.purpose"] == "acp-adapter" &&
		l["zakura.tenant"] == k.tenant && l["zakura.space"] == k.space && l["zakura.computer"] == k.computer
}
func (p *acpWarmPool) take(key acpShellKey) *acpShell {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped {
		return nil
	}
	shell := p.idle[key]
	if shell != nil {
		if !time.Now().Before(shell.expires) {
			return nil
		}
		delete(p.idle, key)
		shell.timer.Stop()
	}
	return shell
}
func (p *acpWarmPool) put(s *acpShell) bool {
	s.expires = time.Now().Add(p.ttl)
	return p.restore(s)
}
func (p *acpWarmPool) restore(s *acpShell) bool {
	p.mu.Lock()
	select {
	case <-s.key.runner.done:
		p.mu.Unlock()
		return false
	default:
	}
	if p.stopped || p.limit == 0 || p.idle[s.key] != nil {
		p.mu.Unlock()
		return false
	}
	// A full pool keeps the most recently used projects: evict the oldest slot.
	var victim *acpShell
	if len(p.idle) >= p.limit {
		for _, candidate := range p.idle {
			if victim == nil || candidate.parked.Before(victim.parked) {
				victim = candidate
			}
		}
		delete(p.idle, victim.key)
		victim.timer.Stop()
	}
	s.parked = time.Now()
	p.idle[s.key] = s
	s.timer = time.AfterFunc(time.Until(s.expires), func() { p.evict(s) })
	p.mu.Unlock()
	if victim != nil {
		go p.cleanup(victim)
	}
	return true
}

func (p *acpWarmPool) cleanup(s *acpShell) {
	if s.id == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if err := cleanupWorkspaceContainer(ctx, s.key.runner, s.remote, s.id); err != nil {
		slog.Warn("ACP empty shell cleanup unconfirmed", "container", s.id)
	}
}
func (p *acpWarmPool) evict(s *acpShell) {
	p.mu.Lock()
	if p.idle[s.key] != s {
		p.mu.Unlock()
		return
	}
	delete(p.idle, s.key)
	s.timer.Stop()
	p.mu.Unlock()
	p.cleanup(s)
}
func (p *acpWarmPool) drain(tenant string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	if tenant == "" {
		p.stopped = true
	}
	var slots []*acpShell
	for k, s := range p.idle {
		if tenant == "" || k.tenant == tenant {
			slots = append(slots, s)
		}
	}
	p.mu.Unlock()
	for _, s := range slots {
		p.evict(s)
	}
}

// Only an exact daemon response for this full Docker ID proves absence.
func (s *acpShell) absent(err error) bool {
	if err == nil {
		return false
	}
	switch strings.ToLower(err.Error()) {
	case "docker inspect: error: no such object: " + s.id, "docker inspect: error response from daemon: no such container: " + s.id, "docker inspect: error: no such container: " + s.id:
		return true
	}
	return false
}
func (p *acpWarmPool) acquire(ctx context.Context, h *handler, exec *resolvedExecution, s *acpShell, mark func(bool)) error {
	k := s.key
	if cached := p.take(k); cached != nil {
		end := acpPhase(ctx, "warm.health")
		var actual acpSidecarContainer
		err := s.remote.call(ctx, "docker.inspect", map[string]any{"id": cached.id}, &actual)
		end()
		if err == nil && cached.matches(actual) {
			s.id, s.name = cached.id, cached.name
			return nil
		}
		// Only a known, idle slot can be rebuilt. Never retry a process launch.
		if err != nil && !cached.absent(err) {
			// A failed read proves nothing. Keep the original expiry and never
			// issue a second create or exec on this uncertain response.
			retry := &acpShell{key: k, id: cached.id, name: cached.name, remote: cached.remote, expires: cached.expires}
			if !p.restore(retry) {
				slog.Warn("ACP idle shell health unknown", "container", cached.id)
			}
			return err
		}
		if err == nil && !cached.owns(actual) {
			return errors.New("ACP shell ownership changed")
		}
		if err == nil || cached.remote.workspace != nil {
			if err := cleanupWorkspaceContainer(ctx, k.runner, cached.remote, cached.id); err != nil {
				return err
			}
		}
	}
	seed := sha256.Sum256([]byte(h.store.id() + "\x00" + k.tenant + "\x00" + k.space + "\x00" + time.Now().UTC().String()))
	s.name = "zakura-acp-" + hex.EncodeToString(seed[:16])
	var c acpSidecarContainer
	mark(true)
	params := map[string]any{"name": s.name, "image": k.image, "acpShell": true, "restart": "no", "workingDir": "/workspace", "labels": map[string]string{"zakura.purpose": "acp-adapter", "zakura.acp-shell": "v1", "zakura.tenant": k.tenant, "zakura.space": k.space, "zakura.computer": k.computer, acpInstanceLabel: acpProcessInstance}}
	if len(s.subpaths) > 0 {
		params["workspaceSubpaths"] = s.subpaths
	}
	err := h.createWorkspaceSidecar(ctx, k.runner, exec, params, &c)
	if err != nil {
		return err
	}
	if id, err := hex.DecodeString(c.DockerID); err != nil || len(id) != 32 {
		return errors.New("invalid ACP shell container ID")
	}
	s.id = c.DockerID
	if !s.owns(c) {
		s.id = ""
		return errors.New("ACP shell ownership check failed")
	}
	if !s.matches(c) {
		return errors.New("ACP shell identity or isolation check failed")
	}
	return nil
}

// Stop first: closing the docker exec client alone is NOT proof that the
// adapter and its descendants are dead. Reheat only a confirmed empty shell.
func (p *acpWarmPool) park(ctx context.Context, s *acpShell) bool {
	p.mu.Lock()
	full := p.stopped || p.limit == 0 || p.idle[s.key] != nil
	p.mu.Unlock()
	if full {
		return false
	}
	var ack struct {
		OK bool `json:"ok"`
	}
	if err := s.remote.call(ctx, "docker.stop", map[string]any{"id": s.id}, &ack); err != nil || !ack.OK {
		return false
	}
	var c acpSidecarContainer
	if err := s.remote.call(ctx, "docker.start", map[string]any{"id": s.id}, &c); err != nil || !s.matches(c) {
		return false
	}
	return p.put(s)
}

// Reaping live processes is independent of parking empty Codex containers.
// One-shot task processes already have a mandatory teardown on task completion.
func (rt *acpLiveRuntime) touchIdle() {
	if rt.retiring.Load() || rt.isClosed() || rt.standby.Load() {
		return
	}
	if rt.retired.Load() {
		go rt.closeRetired()
		return
	}
	m := rt.manager
	if m == nil || m.warm == nil || m.warm.liveTTL <= 0 || strings.HasPrefix(rt.sid, acpTaskPrefix) {
		return
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.isClosed() {
		return
	}
	if rt.idleTimer != nil {
		rt.idleTimer.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(m.warm.liveTTL, func() {
		rt.mu.Lock()
		current := rt.idleTimer == timer
		rt.mu.Unlock()
		if !current {
			return
		}
		// Cleanup with no original MCP caller is limited to this exact runtime;
		// it cannot grant tools, impersonate an admin or reconcile credentials.
		actor := httpx.Principal{TenantID: rt.tenantID}
		if rt.mcpActor != nil {
			actor = *rt.mcpActor
		}
		ctx, cancel := context.WithTimeout(m.h.deps.RunContext(), 15*time.Second)
		defer cancel()
		ctx = httpx.WithPrincipal(ctx, actor)
		if _, err := m.h.closeACPIfIdle(ctx, actor, rt.agentID, rt.sid, rt, timer); err != nil && ctx.Err() != context.Canceled {
			rt.touchIdle()
		}
	})
	rt.idleTimer = timer
}

func (rt *acpLiveRuntime) canReap(timer *time.Timer) bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.canReapLocked(timer)
}

func (rt *acpLiveRuntime) canReapLocked(timer *time.Timer) bool {
	return rt.idleTimer == timer && !rt.retiring.Load() && rt.quietLocked() &&
		(rt.state["state"] == "auth_required" || rt.state["state"] == "idle" && rt.restorable())
}

// Called only after the final durable run check, with authMu still held.
// Close callback admission in the same critical section as the final idle test.
func (rt *acpLiveRuntime) claimIdleClose(timer *time.Timer) bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.canReapLocked(timer) {
		return false
	}
	rt.retiring.Store(true)
	return true
}
