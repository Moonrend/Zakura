// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"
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

// ownedACPContainers lists the containers live runtimes of this process use,
// and the Spaces where something is starting, reclaiming or closing (their
// containers are left alone by an own-instance sweep).
func (m *acpRuntimeManager) ownedACPContainers() (map[string]bool, map[string]bool) {
	owned, busy := map[string]bool{}, map[string]bool{}
	m.mu.Lock()
	for _, rt := range m.runtimes {
		if !rt.isClosed() && rt.containerID != "" {
			owned[rt.containerID] = true
		}
	}
	for _, flight := range m.starting {
		busy[flight.spaceID] = true
	}
	pool := m.standby
	m.mu.Unlock()
	if pool != nil {
		pool.mu.Lock()
		for _, e := range pool.items {
			if e.rt != nil && e.rt.containerID != "" {
				owned[e.rt.containerID] = true
			}
			if e.cancel != nil {
				busy[e.key.space] = true
			}
		}
		for space, n := range pool.reclaiming {
			if n > 0 {
				busy[space] = true
			}
		}
		pool.mu.Unlock()
	}
	if m.warm != nil {
		m.warm.mu.Lock()
		for _, shell := range m.warm.idle {
			owned[shell.id] = true
		}
		m.warm.mu.Unlock()
	}
	return owned, busy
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
	owned, busy := m.ownedACPContainers()
	orphan := func(c acpSidecarContainer) bool {
		l := c.Labels
		if c.DockerID == "" || l["zakura.space"] == "" || space != "" && l["zakura.space"] != space || owned[c.DockerID] {
			return false
		}
		if l[acpInstanceLabel] != acpProcessInstance {
			return true
		}
		return own && l["zakura.purpose"] == "acp-adapter" && !busy[l["zakura.space"]]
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

// profileActive reports whether this process runs or starts anything on the
// profile (its own cleanup is then still in progress).
func (m *acpRuntimeManager) profileActive(tenant, space, profile string) bool {
	key := acpProfileKey{tenant, space, profile}
	m.mu.Lock()
	for _, rt := range m.runtimes {
		if rt.profileKey() == key && !rt.isClosed() {
			m.mu.Unlock()
			return true
		}
	}
	for _, flight := range m.starting {
		if (acpProfileKey{flight.tenantID, flight.spaceID, flight.profileID}) == key {
			m.mu.Unlock()
			return true
		}
	}
	pool := m.standby
	m.mu.Unlock()
	if pool == nil {
		return false
	}
	pool.mu.Lock()
	defer pool.mu.Unlock()
	for _, e := range pool.items {
		if (acpProfileKey{e.key.tenant, e.key.space, e.key.profile}) == key && (e.rt != nil || e.cancel != nil) {
			return true
		}
	}
	return pool.reclaiming[space] > 0
}

// clearACPCleanupQuarantine lifts uncertain profile intents of a Space whose
// ACP containers were just confirmed gone. Intents of earlier server
// instances always qualify (the runner closed their streams when this process
// took over); with own also this instance's settled ones for profiles that run
// in containers. Credential outcomes that are unknown (a device login still
// persisting, an interactive or recovering lock) keep their quarantine.
func (m *acpRuntimeManager) clearACPCleanupQuarantine(ctx context.Context, tenant, space string, own bool) int {
	h := m.h
	var rows []struct {
		Token      string `gorm:"column:token"`
		IntentJSON string `gorm:"column:intent_json"`
		UpdatedAt  int64  `gorm:"column:updated_at"`
	}
	if err := h.deps.Gorm.WithContext(ctx).Table("computer_workspace_shared_leases").Select("token,intent_json,updated_at").Where("tenant_id=? AND space_id=?", tenant, space).Find(&rows).Error; err != nil {
		return 0
	}
	now := h.store.now().UnixMilli()
	cleared := 0
	for _, row := range rows {
		var intent workspaceIntent
		if json.Unmarshal([]byte(row.IntentJSON), &intent) != nil || !intent.Uncertain || intent.SharedProfile == "" {
			continue
		}
		profile := intent.SharedProfile
		earlier := row.UpdatedAt < m.startedMs
		if !earlier && (!own || now-row.UpdatedAt < acpCleanupSettle.Milliseconds() || !m.containerProfile(ctx, tenant, space, profile)) {
			continue
		}
		if m.profileActive(tenant, space, profile) {
			continue
		}
		var unknown int64
		if err := h.deps.Gorm.WithContext(ctx).Table(acpDeviceTable).Where("tenant_id=? AND space_id=? AND profile_id=? AND status IN ?", tenant, space, profile, []string{"unknown", "persisting"}).Count(&unknown).Error; err != nil || unknown != 0 {
			continue
		}
		var locks []struct {
			Kind      string `gorm:"column:kind"`
			ExpiresAt int64  `gorm:"column:expires_at"`
		}
		if err := h.deps.Gorm.WithContext(ctx).Table("acp_profile_auth_locks").Select("kind,expires_at").Where("tenant_id=? AND space_id=? AND profile_id=?", tenant, space, profile).Find(&locks).Error; err != nil {
			continue
		}
		held := false
		for _, lock := range locks {
			held = held || lock.Kind == "terminal" || lock.Kind == "recovering" || lock.ExpiresAt > now
		}
		if held {
			continue
		}
		result := h.deps.Gorm.WithContext(ctx).Exec(`DELETE FROM computer_workspace_shared_leases WHERE tenant_id=? AND space_id=? AND token=? AND intent_json=? AND updated_at=?`, tenant, space, row.Token, row.IntentJSON, row.UpdatedAt)
		if result.Error != nil || result.RowsAffected != 1 {
			continue
		}
		cleared++
		slog.Info("ACP cleanup confirmed; profile released", "space", space, "profile", profile, "earlierInstance", earlier, "cause", intent.LastError)
	}
	if cleared > 0 {
		m.mu.Lock()
		if m.authChanged != nil {
			close(m.authChanged)
			m.authChanged = nil
		}
		m.mu.Unlock()
	}
	return cleared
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
func (m *acpRuntimeManager) reconcileSpaceCleanup(tenant, space string) {
	h := m.h
	delay := acpReconcileDelay
	for attempt := 0; attempt < 6; attempt++ {
		select {
		case <-h.deps.RunContext().Done():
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
		go func() {
			defer func() {
				m.mu.Lock()
				delete(m.reconciling, space)
				m.mu.Unlock()
			}()
			m.reconcileSpaceCleanup(key.tenant, key.space)
		}()
	}
}
