// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	protocol "github.com/Moonrend/Zakura/apps/agent/workspace"
)

// acpProcessInstance is stamped on every ACP container this server process
// creates (adapters, warm shells, login sidecars). Once a runner node is
// connected to this process, containers of other instances have no live
// owner: the runner closed the old connection's streams and only this process
// can talk to it.
var acpProcessInstance = rand.Text()

const acpInstanceLabel = "zakura.acp-instance"

// errACPProfileQuarantined: an earlier operation on the profile left its
// cleanup unconfirmed. A reconcile confirms the cleanup and lifts it.
var errACPProfileQuarantined = fmt.Errorf("%w: %w", errACPAuthReconcileRequired, errACPCleanupUnconfirmed)

// An uncertain intent younger than this may still belong to a runner call of
// this process that has not returned yet.
const acpCleanupSettle = 30 * time.Second

// First wait of a background reconcile (a variable for tests).
var acpReconcileDelay = 2 * time.Second

// acpOwners is what this process still uses: containers of live runtimes
// (on the runner's current connection), sessions that are starting, and
// Spaces where a draft is being returned to the pool.
type acpOwners struct {
	containers map[string]bool
	starting   map[string]bool // session IDs
	reclaiming map[string]bool // Space IDs
}

// liveOn reports whether rt still runs on its node's current connection. A
// runtime of a replaced connection lost its streams (the runner closed them).
func (m *acpRuntimeManager) liveOn(rt *acpLiveRuntime) bool {
	if rt.isClosed() || rt.runner == nil || m.h.hub == nil {
		return false
	}
	current, err := m.h.hub.get(rt.runner.nodeID)
	return err == nil && current == rt.runner
}

func (m *acpRuntimeManager) ownedACPContainers() acpOwners {
	o := acpOwners{containers: map[string]bool{}, starting: map[string]bool{}, reclaiming: map[string]bool{}}
	m.mu.Lock()
	var live []*acpLiveRuntime
	for _, rt := range m.runtimes {
		live = append(live, rt)
	}
	for key := range m.starting {
		_, sid, _ := strings.Cut(key, "\x00")
		o.starting[sid] = true
	}
	pool := m.standby
	m.mu.Unlock()
	if pool != nil {
		pool.mu.Lock()
		for _, e := range pool.items {
			if e.rt != nil {
				live = append(live, e.rt)
			}
			if e.cancel != nil && e.sid != "" {
				o.starting[e.sid] = true
			}
		}
		for space, n := range pool.reclaiming {
			if n > 0 {
				o.reclaiming[space] = true
			}
		}
		pool.mu.Unlock()
	}
	for _, rt := range live {
		if rt.containerID != "" && m.liveOn(rt) {
			o.containers[rt.containerID] = true
		}
	}
	if m.warm != nil {
		m.warm.mu.Lock()
		for _, shell := range m.warm.idle {
			o.containers[shell.id] = true
		}
		m.warm.mu.Unlock()
	}
	return o
}

// sweepACPContainers removes the ACP containers on runner that no live
// runtime owns: always those of earlier server instances, and with own also
// this instance's unowned adapters in Spaces with nothing in flight. With
// space set only that Space is swept. It returns the Spaces where an orphan
// is still present after the sweep.
func (m *acpRuntimeManager) sweepACPContainers(ctx context.Context, runner *runnerSession, space string, own bool) (map[string]bool, error) {
	h := m.h
	list := func() ([]acpSidecarContainer, error) {
		var all []acpSidecarContainer
		for _, purpose := range []string{"acp-adapter", "acp-login"} {
			var part []acpSidecarContainer
			if err := runner.call(ctx, "docker.list", map[string]any{"label": "zakura.purpose=" + purpose}, &part); err != nil {
				return nil, err
			}
			all = append(all, part...)
		}
		return all, nil
	}
	owners := m.ownedACPContainers()
	orphan := func(c acpSidecarContainer) bool {
		l := c.Labels
		if c.DockerID == "" || l["zakura.space"] == "" || space != "" && l["zakura.space"] != space || owners.containers[c.DockerID] {
			return false
		}
		if l[acpInstanceLabel] != acpProcessInstance {
			return true
		}
		// This process's adapter with no live owner: a runtime that was lost
		// with a replaced runner connection, or a failed start. Not one that
		// is still starting, a warm shell or a draft going back to the pool.
		return own && l["zakura.purpose"] == "acp-adapter" && l["zakura.acp-shell"] == "" &&
			!owners.starting[l["zakura.session"]] && !owners.reclaiming[l["zakura.space"]]
	}
	containers, err := list()
	if err != nil {
		return nil, err
	}
	execs := map[string]*resolvedExecution{}
	execFor := func(tenant, space string) *resolvedExecution {
		if exec, ok := execs[space]; ok {
			return exec
		}
		execs[space] = nil
		var agent string
		if h.deps.Gorm.WithContext(ctx).Table("agents").Select("id").Where("tenant_id=? AND space_id=?", tenant, space).Order("created_at,id").Limit(1).Scan(&agent).Error != nil || agent == "" {
			return nil
		}
		if exec, err := resolveACPHost(ctx, h, tenant, agent, ""); err == nil {
			execs[space] = exec
		}
		return execs[space]
	}
	removed := 0
	for _, c := range containers {
		if !orphan(c) {
			continue
		}
		stopCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		var err error
		if instance := c.Labels["zakura.workspace-instance"]; instance != "" {
			// Workspace containers are removed through the instance's
			// effect ledger, which needs the pinned binding.
			exec := execFor(c.Labels["zakura.tenant"], c.Labels["zakura.space"])
			if exec == nil || exec.workspace == nil || exec.workspace.Target.InstanceID != instance || exec.nodeID != runner.nodeID {
				err = errors.New("the container's workspace binding is no longer current")
			} else {
				err = cleanupWorkspaceContainer(stopCtx, runner, h.executionRemote(runner, exec), c.DockerID)
			}
		} else {
			err = runner.call(stopCtx, "docker.stop", map[string]any{"id": c.DockerID, "remove": true}, nil)
		}
		cancel()
		if err != nil {
			slog.Warn("ACP orphan container not removed", "node", runner.nodeID, "space", c.Labels["zakura.space"], "container", c.DockerID, "error", err)
			continue
		}
		removed++
	}
	if removed > 0 {
		slog.Info("ACP orphan containers removed", "node", runner.nodeID, "containers", removed)
	}
	after, err := list()
	if err != nil {
		return nil, err
	}
	left := map[string]bool{}
	for _, c := range after {
		if orphan(c) {
			left[c.Labels["zakura.space"]] = true
		}
	}
	return left, nil
}

// profileActive reports whether this process still has remote work on the
// profile: a live runtime on the runner's current connection, or a start past
// its first remote effect. A start that is refused before any effect (for
// example by the quarantine itself) does not count.
func (m *acpRuntimeManager) profileActive(tenant, space, profile string) bool {
	key := acpProfileKey{tenant, space, profile}
	m.mu.Lock()
	var live []*acpLiveRuntime
	for _, rt := range m.runtimes {
		if rt.profileKey() == key {
			live = append(live, rt)
		}
	}
	for _, flight := range m.starting {
		if (acpProfileKey{flight.tenantID, flight.spaceID, flight.profileID}) == key && !flight.preEffect.Load() {
			m.mu.Unlock()
			return true
		}
	}
	pool := m.standby
	m.mu.Unlock()
	if pool != nil {
		pool.mu.Lock()
		for _, e := range pool.items {
			if (acpProfileKey{e.key.tenant, e.key.space, e.key.profile}) != key {
				continue
			}
			if e.rt != nil {
				live = append(live, e.rt)
			}
			if e.cancel != nil && e.flight != nil && !e.flight.preEffect.Load() {
				pool.mu.Unlock()
				return true
			}
		}
		reclaiming := pool.reclaiming[space] > 0
		pool.mu.Unlock()
		if reclaiming {
			return true
		}
	}
	for _, rt := range live {
		if m.liveOn(rt) {
			return true
		}
	}
	return false
}

// clearACPCleanupQuarantine lifts the profile quarantine of a Space whose
// ACP containers were just confirmed gone (no orphan left on its node). A
// profile lease qualifies when its owner is gone:
//   - an earlier server process held it (the runner closed that process's
//     streams when this one took over);
//   - it was marked before the node's current connection (the runner closed
//     the old connection's streams);
//   - its recorded failure is a request the runner refused before creating
//     anything (a workspace subpath check);
//   - with own, it is this process's, settled, and the profile runs in
//     containers (removing the container ended every process in it).
//
// An expired profile lease of an earlier process (never released) is also
// cleared, and so are expired authentication locks left behind (protocol,
// device, pending terminal, recovering). Unknown credential outcomes keep
// their quarantine: a device login still persisting, an interactive terminal
// login.
func (m *acpRuntimeManager) clearACPCleanupQuarantine(ctx context.Context, tenant, space string, own bool) int {
	h := m.h
	var rows []struct {
		Token      string `gorm:"column:token"`
		IntentJSON string `gorm:"column:intent_json"`
		UpdatedAt  int64  `gorm:"column:updated_at"`
		ExpiresAt  int64  `gorm:"column:expires_at"`
	}
	if err := h.deps.Gorm.WithContext(ctx).Table("computer_workspace_shared_leases").Select("token,intent_json,updated_at,expires_at").Where("tenant_id=? AND space_id=?", tenant, space).Find(&rows).Error; err != nil {
		return 0
	}
	now := h.store.now().UnixMilli()
	connected := m.nodeConnectedAt(ctx, tenant, space)
	credentialUnknown := func(profile string) bool {
		var unknown int64
		err := h.deps.Gorm.WithContext(ctx).Table(acpDeviceTable).Where("tenant_id=? AND space_id=? AND profile_id=? AND status IN ?", tenant, space, profile, []string{"unknown", "persisting"}).Count(&unknown).Error
		return err != nil || unknown != 0
	}
	type lockRow struct {
		Kind      string `gorm:"column:kind"`
		ExpiresAt int64  `gorm:"column:expires_at"`
	}
	lockOf := func(profile string) (lockRow, bool) {
		var locks []lockRow
		if h.deps.Gorm.WithContext(ctx).Table("acp_profile_auth_locks").Select("kind,expires_at").Where("tenant_id=? AND space_id=? AND profile_id=?", tenant, space, profile).Find(&locks).Error != nil || len(locks) == 0 {
			return lockRow{}, false
		}
		return locks[0], true
	}
	// An abandoned lock blocks as much as the lease; an active one belongs to
	// someone.
	abandonedLock := func(l lockRow) bool { return l.ExpiresAt <= now && l.Kind != "terminal" }
	cleared := 0
	released := map[string]bool{}
	for _, row := range rows {
		var intent workspaceIntent
		if json.Unmarshal([]byte(row.IntentJSON), &intent) != nil || intent.SharedProfile == "" {
			continue
		}
		profile := intent.SharedProfile
		earlier := row.UpdatedAt < m.startedMs
		abandoned := earlier && !intent.Uncertain && row.ExpiresAt <= now
		if !intent.Uncertain && !abandoned {
			continue
		}
		ownerGone := earlier || connected > 0 && row.UpdatedAt < connected || acpCreateRefusedBeforeEffect(errors.New(intent.LastError)) ||
			own && now-row.UpdatedAt >= acpCleanupSettle.Milliseconds() && m.containerProfile(ctx, tenant, space, profile)
		if !ownerGone || m.profileActive(tenant, space, profile) || credentialUnknown(profile) {
			continue
		}
		if lock, ok := lockOf(profile); ok && !abandonedLock(lock) {
			continue
		}
		result := h.deps.Gorm.WithContext(ctx).Exec(`DELETE FROM computer_workspace_shared_leases WHERE tenant_id=? AND space_id=? AND token=? AND intent_json=? AND updated_at=?`, tenant, space, row.Token, row.IntentJSON, row.UpdatedAt)
		if result.Error != nil || result.RowsAffected != 1 {
			continue
		}
		cleared++
		released[profile] = true
		slog.Info("ACP cleanup confirmed; profile released", "space", space, "profile", profile, "earlierInstance", earlier, "abandoned", abandoned, "cause", intent.LastError)
	}
	// Expired locks the profile's quarantine (or an interrupted recovery)
	// left behind, once nothing on the profile is quarantined or running.
	var locks []struct {
		Profile   string `gorm:"column:profile_id"`
		Kind      string `gorm:"column:kind"`
		Token     string `gorm:"column:token"`
		ExpiresAt int64  `gorm:"column:expires_at"`
	}
	_ = h.deps.Gorm.WithContext(ctx).Table("acp_profile_auth_locks").Select("profile_id,kind,token,expires_at").Where("tenant_id=? AND space_id=? AND expires_at<=?", tenant, space, now).Find(&locks).Error
	for _, lock := range locks {
		if lock.Kind == "terminal" || m.profileQuarantined(ctx, tenant, space, lock.Profile) || m.profileActive(tenant, space, lock.Profile) || credentialUnknown(lock.Profile) || lock.Kind == "device" && m.deviceAttemptActive(ctx, tenant, space, lock.Profile) {
			continue
		}
		result := h.deps.Gorm.WithContext(ctx).Exec(`DELETE FROM acp_profile_auth_locks WHERE tenant_id=? AND space_id=? AND profile_id=? AND token=? AND expires_at<=?`, tenant, space, lock.Profile, lock.Token, now)
		if result.Error != nil || result.RowsAffected != 1 {
			continue
		}
		cleared++
		released[lock.Profile] = true
		slog.Info("ACP expired authentication lock released", "space", space, "profile", lock.Profile, "kind", lock.Kind)
	}
	if cleared > 0 {
		m.mu.Lock()
		if m.authChanged != nil {
			close(m.authChanged)
			m.authChanged = nil
		}
		m.mu.Unlock()
		// Standbys waiting out a backoff start now.
		m.standbys().retryNow(tenant, space)
	}
	return cleared
}

func (m *acpRuntimeManager) profileQuarantined(ctx context.Context, tenant, space, profile string) bool {
	var rows []string
	if err := m.h.deps.Gorm.WithContext(ctx).Table("computer_workspace_shared_leases").Where("tenant_id=? AND space_id=?", tenant, space).Pluck("intent_json", &rows).Error; err != nil {
		return true
	}
	for _, raw := range rows {
		var intent workspaceIntent
		if json.Unmarshal([]byte(raw), &intent) != nil || intent.Uncertain && intent.SharedProfile == profile {
			return true
		}
	}
	return false
}

func (m *acpRuntimeManager) deviceAttemptActive(ctx context.Context, tenant, space, profile string) bool {
	var n int64
	err := m.h.deps.Gorm.WithContext(ctx).Table(acpDeviceTable).Where("tenant_id=? AND space_id=? AND profile_id=? AND status IN ?", tenant, space, profile, []string{"starting", "pending", "polling", "persisting", "unknown"}).Count(&n).Error
	return err != nil || n != 0
}

// nodeConnectedAt is when the Space's runner node connected to this process
// (0 if unknown).
func (m *acpRuntimeManager) nodeConnectedAt(ctx context.Context, tenant, space string) int64 {
	var node string
	_ = m.h.deps.Gorm.WithContext(ctx).Table("spaces").Select("COALESCE(runtime_node_id,'')").Where("tenant_id=? AND id=?", tenant, space).Scan(&node).Error
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.connectedAt[node]
}

func (m *acpRuntimeManager) containerProfile(ctx context.Context, tenant, space, profile string) bool {
	var agent string
	if m.h.deps.Gorm.WithContext(ctx).Table("agents").Select("id").Where("tenant_id=? AND space_id=?", tenant, space).Order("created_at,id").Limit(1).Scan(&agent).Error != nil || agent == "" {
		return false
	}
	resolved, err := m.h.acpProfile(ctx, tenant, agent, profile)
	if err != nil {
		return false
	}
	image, _ := resolved["image"].(string)
	return image != ""
}

// reconcileSpaceCleanup sweeps a Space's orphaned ACP containers (including
// this instance's) and lifts the quarantine they caused. It retries with
// backoff until the cleanup is confirmed, so a 「稍后重试」 converges.
func (m *acpRuntimeManager) reconcileSpaceCleanup(tenant, space string, delay time.Duration, stop <-chan struct{}) {
	h := m.h
	for attempt := 0; attempt < 6; attempt++ {
		select {
		case <-h.deps.RunContext().Done():
			return
		case <-stop:
			return
		case <-time.After(delay):
		}
		delay = min(2*delay, 30*time.Second)
		ctx, cancel := context.WithTimeout(h.deps.RunContext(), time.Minute)
		var agent string
		_ = h.deps.Gorm.WithContext(ctx).Table("agents").Select("id").Where("tenant_id=? AND space_id=?", tenant, space).Order("created_at,id").Limit(1).Scan(&agent).Error
		node := ""
		if exec, resolveErr := resolveACPHost(ctx, h, tenant, agent, ""); resolveErr == nil {
			node = exec.nodeID
		} else {
			// No agent yet (a login from the settings page): the Space's node.
			_ = h.deps.Gorm.WithContext(ctx).Table("spaces").Select("COALESCE(runtime_node_id,'')").Where("tenant_id=? AND id=?", tenant, space).Scan(&node).Error
		}
		runner, err := h.hub.get(node)
		var left map[string]bool
		if err == nil {
			left, err = m.sweepACPContainers(ctx, runner, space, true)
		}
		done := false
		if err == nil && !left[space] {
			m.forgetConfirmedClosed(runner.nodeID, space)
			m.clearACPCleanupQuarantine(ctx, tenant, space, true)
			done = !m.quarantined(ctx, tenant, space)
		}
		cancel()
		if done {
			return
		}
		slog.Info("ACP cleanup not confirmed yet; retrying", "space", space, "attempt", attempt+1, "error", err)
	}
}

func (m *acpRuntimeManager) quarantined(ctx context.Context, tenant, space string) bool {
	var rows []string
	if err := m.h.deps.Gorm.WithContext(ctx).Table("computer_workspace_shared_leases").Where("tenant_id=? AND space_id=?", tenant, space).Pluck("intent_json", &rows).Error; err != nil {
		return true
	}
	for _, raw := range rows {
		var intent workspaceIntent
		if json.Unmarshal([]byte(raw), &intent) != nil || intent.Uncertain && intent.SharedProfile != "" {
			return true
		}
	}
	return false
}

// reconcileCleanupLater starts one background reconcile per Space.
func (m *acpRuntimeManager) reconcileCleanupLater(keys map[acpProfileKey]bool) {
	if m == nil || m.h.hub == nil {
		return
	}
	for key := range keys {
		space := key.tenant + "\x00" + key.space
		m.mu.Lock()
		if m.reconciling == nil {
			m.reconciling = map[string]bool{}
		}
		running := m.reconciling[space]
		m.reconciling[space] = true
		m.mu.Unlock()
		if running {
			continue
		}
		delay, stop := acpReconcileDelay, m.closedCh()
		go func() {
			defer func() {
				m.mu.Lock()
				delete(m.reconciling, space)
				m.mu.Unlock()
			}()
			m.reconcileSpaceCleanup(key.tenant, key.space, delay, stop)
		}()
	}
}

// acpInteractiveLoginActive reports whether a member's interactive login
// (device code or login terminal) holds the profile.
func (h *handler) acpInteractiveLoginActive(ctx context.Context, tenant, space, profile string) bool {
	var n int64
	err := h.deps.Gorm.WithContext(ctx).Table("acp_profile_auth_locks").Where("tenant_id=? AND space_id=? AND profile_id=? AND kind IN ? AND expires_at>?", tenant, space, profile, []string{"device", "terminal-pending", "terminal"}, h.store.now().UnixMilli()).Count(&n).Error
	return err == nil && n != 0
}

// closedCh is closed by closeAll: background reconciles end with the manager.
func (m *acpRuntimeManager) closedCh() <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed == nil {
		m.closed = make(chan struct{})
		if m.stopped {
			close(m.closed)
		}
	}
	return m.closed
}

// The overall budget of the shutdown cleanup (dev restarts stay fast).
const acpShutdownCleanupBudget = 3 * time.Second

// shutdown runs shutdownCleanup once; a concurrent caller waits for it.
func (m *acpRuntimeManager) shutdown(ctx context.Context) {
	m.shutdownOne.Do(func() { m.shutdownCleanup(ctx) })
}

// shutdownCleanup removes this process's ACP containers before the runner
// connections close: one batch per runner and workspace instance, selected by
// this process's instance label through the instance's binding. It stops new
// starts first. Whatever does not finish within ctx is left to the sweep when
// the node reconnects.
func (m *acpRuntimeManager) shutdownCleanup(ctx context.Context) {
	h := m.h
	started := time.Now()
	type batch struct {
		runner  *runnerSession
		remote  *remoteWorkspace
		known   []string // fallback for runners without workspace.removeLabeled
		binding protocol.Binding
	}
	batches := map[string]*batch{}
	var plain []struct {
		runner *runnerSession
		id     string
	}
	add := func(runner *runnerSession, remote *remoteWorkspace, id string) {
		if runner == nil {
			return
		}
		if remote == nil || remote.workspace == nil {
			if id != "" {
				plain = append(plain, struct {
					runner *runnerSession
					id     string
				}{runner, id})
			}
			return
		}
		key := runner.nodeID + "\x00" + remote.workspace.Target.InstanceID
		b := batches[key]
		if b == nil {
			b = &batch{runner: runner, remote: remote, binding: *remote.workspace}
			batches[key] = b
		}
		if id != "" {
			b.known = append(b.known, id)
		}
	}
	spaces := map[[2]string]bool{} // something is starting there
	m.mu.Lock()
	m.stopped = true
	m.cancelStartsLocked("")
	for _, rt := range m.runtimes {
		add(rt.runner, rt.remote, rt.containerID)
	}
	for _, flight := range m.starting {
		spaces[[2]string{flight.tenantID, flight.spaceID}] = true
	}
	pool := m.standby
	m.mu.Unlock()
	if pool != nil {
		pool.mu.Lock()
		pool.stopped = true
		for _, e := range pool.items {
			if e.rt != nil {
				add(e.rt.runner, e.rt.remote, e.rt.containerID)
			}
			if e.cancel != nil {
				spaces[[2]string{e.key.tenant, e.key.space}] = true
			}
		}
		pool.mu.Unlock()
	}
	if m.warm != nil {
		m.warm.mu.Lock()
		for _, shell := range m.warm.idle {
			add(shell.key.runner, shell.remote, shell.id)
		}
		m.warm.mu.Unlock()
	}
	for space := range spaces {
		var agent string
		if h.deps.Gorm.WithContext(ctx).Table("agents").Select("id").Where("tenant_id=? AND space_id=?", space[0], space[1]).Order("created_at,id").Limit(1).Scan(&agent).Error != nil || agent == "" {
			continue
		}
		if exec, err := resolveACPHost(ctx, h, space[0], agent, ""); err == nil {
			if runner, err := h.hub.get(exec.nodeID); err == nil {
				add(runner, h.executionRemote(runner, exec), "")
			}
		}
	}
	if len(batches) == 0 && len(plain) == 0 {
		return
	}
	var mu sync.Mutex
	removed, remaining := 0, 0
	var wg sync.WaitGroup
	for _, b := range batches {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var out struct {
				Removed   int `json:"removed"`
				Remaining int `json:"remaining"`
			}
			err := b.runner.call(ctx, "workspace.removeLabeled", map[string]any{"workspace": b.binding, "label": acpInstanceLabel + "=" + acpProcessInstance}, &out)
			if err != nil && strings.Contains(err.Error(), "unsupported workspace method") {
				// An older runner: remove the containers this process knows.
				out.Removed, out.Remaining, err = 0, 0, nil
				for _, id := range b.known {
					if cleanupWorkspaceContainer(ctx, b.runner, b.remote, id) == nil {
						out.Removed++
					} else {
						out.Remaining++
					}
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				remaining += len(b.known)
				return
			}
			removed += out.Removed
			remaining += out.Remaining
		}()
	}
	for _, c := range plain {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := c.runner.call(ctx, "docker.stop", map[string]any{"id": c.id, "remove": true}, nil)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				remaining++
			} else {
				removed++
			}
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
	mu.Lock()
	slog.Info("ACP containers removed at shutdown", "removed", removed, "remaining", remaining, "complete", ctx.Err() == nil, "elapsed", time.Since(started).Round(time.Millisecond))
	mu.Unlock()
}

// forgetConfirmedClosed drops closed runtimes of a Space whose ACP containers
// were just confirmed gone on node: their unconfirmed cleanup (for example a
// stream lost with a replaced runner connection) is now confirmed, so a
// credential drain must not keep joining it.
func (m *acpRuntimeManager) forgetConfirmedClosed(node, space string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, rt := range m.runtimes {
		if rt.isClosed() && rt.spaceID == space && rt.runner != nil && rt.runner.nodeID == node {
			delete(m.runtimes, key)
		}
	}
}
