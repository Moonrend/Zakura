// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"github.com/Moonrend/Zakura/apps/server/internal/computers"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

func acpTaskTool() agentTool {
	return directBuiltinWithOutput("acp_task", `List enabled ACP executors in this Space before choosing a profileId. Start a self-contained text task asynchronously in the current project. Use only workspace-relative paths. Never transfer files, secrets or local paths. Stay in charge and return immediately. You will resume automatically with results or errors. Use status or cancel with taskId. Retry only a retryable pre-dispatch failure with retryOf and an authorized profileId, after diagnosis. Never replay an uncertain operation.`, map[string]any{
		"action":      map[string]any{"type": "string", "description": "List authorized executors or start, inspect, cancel or retry a task.", "enum": []string{"list", "start", "status", "cancel", "retry"}},
		"profileId":   map[string]any{"type": "string", "description": "Exact executor ID from list for start or retry."},
		"instruction": map[string]any{"type": "string", "description": "Text for start. A retry uses the original instruction."},
		"taskId":      map[string]any{"type": "string", "description": "Existing task in this conversation for status or cancel."},
		"retryOf":     map[string]any{"type": "string", "description": "Failed task ID for retry."},
	}, objectOutputSchema(map[string]any{
		"executors": map[string]any{"type": "array", "description": "Authorized ACP executor profiles and availability.", "items": map[string]any{"type": "object"}},
		"task":      map[string]any{"type": "object", "description": "Task identity and current execution state."},
	}), "action")
}

type acpExecutor struct {
	ProfileID           string   `json:"profileId"`
	Name                string   `json:"name"`
	Description         string   `json:"description"`
	Capabilities        []string `json:"capabilities"`
	Online              bool     `json:"online"`
	Busy                bool     `json:"busy"`
	Reachable           bool     `json:"reachable"`
	Reason              string   `json:"reason,omitempty"`
	SpaceID             string   `json:"spaceId"`
	ComputerID          string   `json:"computerId"`
	NodeID              string   `json:"nodeId"`
	Device              string   `json:"device"`
	CallerComputerID    string   `json:"callerComputerId"`
	CallerNodeID        string   `json:"callerNodeId"`
	SameDeviceAsCaller  string   `json:"sameDeviceAsCaller"`
	ProjectID           string   `json:"projectId"`
	Project             string   `json:"project"`
	ProjectNodeID       string   `json:"projectNodeId"`
	SameDeviceAsProject string   `json:"sameDeviceAsProject"`
	WorkingDir          string   `json:"workingDir"`
	Generation          int64    `json:"workspaceGeneration"`
}

// Sessions may predate Bot project threads. Bind legacy DMs by their
// registered user and enabled channel. Projects require a durable ID.
type acpConversationOrigin struct {
	Platform  string `json:"platform"`
	UserID    string `json:"userId"`
	BindingID string `json:"bindingId"`
	SpaceID   string `json:"spaceId"`
	ProjectID string `json:"projectId"`
	BotMode   bool   `json:"botMode"`
}

func acpOrigin(sess Session) acpConversationOrigin {
	var o acpConversationOrigin
	_ = json.Unmarshal(sess.Origin, &o)
	return o
}
func acpTaskCaller(sess Session) bool {
	o := acpOrigin(sess)
	return (sess.Kind == "chat" && !o.BotMode && o.Platform == "") || (sess.Kind == "system" && o.Platform == "zakurabot")
}

// acpTaskACPParent is an ACP conversation calling acp_task through Zakura's
// MCP server. Task workers never qualify (they hold no MCP grant either).
func acpTaskACPParent(sess Session) bool {
	o := acpOrigin(sess)
	return sess.Kind == "acp" && !strings.HasPrefix(sess.ID, acpTaskPrefix) && !o.BotMode && o.Platform == ""
}

func acpDeviceRelation(a, b string) string {
	if a == "" || b == "" {
		return "unknown"
	}
	if a == b {
		return "same"
	}
	return "different"
}

// Recheck the original user and immutable project on both dispatch and wake.
// A scoped token cannot be upgraded to a user credential for a later turn.
func (s *Store) acpTaskScope(ctx context.Context, tenant string, parent Session) (acpExecutor, error) {
	var target acpExecutor
	p, ok := httpx.PrincipalFrom(ctx)
	if !ok || p.TenantID != tenant || p.UserID == "" || p.APIKey || p.OAuth || p.IsResourceBound() || parent.Status != "active" {
		return target, ErrNotFound
	}
	a, err := s.GetAgent(ctx, tenant, parent.AgentID)
	if err != nil {
		return target, err
	}
	target.SpaceID = a.SpaceID
	o := acpOrigin(parent)
	if !(acpTaskCaller(parent) || acpTaskACPParent(parent)) || parent.CreatedByUserID == nil || *parent.CreatedByUserID != p.UserID || httpx.AuthorizeResource(ctx, s.deps, p, a.SpaceID, a.ID) != nil {
		return target, ErrNotFound
	}
	db := s.deps.Gorm.WithContext(ctx)
	var n int64
	if p.SessionID != "" {
		if err := db.Table("user_sessions").Where("id=? AND tenant_id=? AND user_id=? AND revoked_at IS NULL AND expires_at>?", p.SessionID, tenant, p.UserID, runtimeTimeString(s.now())).Count(&n).Error; err != nil {
			return target, err
		}
		if n != 1 {
			return target, ErrNotFound
		}
	}
	if err := db.Table("tenant_memberships m").Joins("JOIN users u ON u.id=m.user_id JOIN tenants t ON t.id=m.tenant_id").Where("m.tenant_id=? AND m.user_id=? AND m.status='active' AND u.status='active' AND t.status='active'", tenant, p.UserID).Count(&n).Error; err != nil {
		return target, err
	}
	if n != 1 {
		return target, ErrNotFound
	}
	if o.Platform == "zakurabot" {
		if o.UserID != p.UserID || o.BindingID == "" || (o.SpaceID != "" && o.SpaceID != a.SpaceID) || (o.ProjectID != "") != (parent.Project != nil && *parent.Project != "") {
			return target, ErrNotFound
		}
		if err := db.Table("agent_channel_bindings").Where("tenant_id=? AND space_id=? AND agent_id=? AND id=? AND platform='zakurabot' AND enabled=TRUE", tenant, a.SpaceID, a.ID, o.BindingID).Count(&n).Error; err != nil {
			return target, err
		}
		if n != 1 {
			return target, ErrNotFound
		}
	}
	target.WorkingDir = "/workspace"
	if parent.Project != nil && *parent.Project != "" {
		slug := *parent.Project
		if strings.ContainsAny(slug, "/\\\x00") || strings.Contains(slug, "..") || slug == "." {
			return target, ErrNotFound
		}
		if err := s.deps.Gorm.WithContext(ctx).Table("space_projects").Select("id").Where("tenant_id=? AND space_id=? AND slug=?", tenant, a.SpaceID, slug).Scan(&target.ProjectID).Error; err != nil {
			return target, err
		}
		if target.ProjectID == "" || o.ProjectID != "" && o.ProjectID != target.ProjectID {
			return target, ErrNotFound
		}
		target.Project = slug
		target.WorkingDir = acpProjectDir(slug)
	}
	return target, nil
}

// Inventory is read-only. In particular, do not probe/start adapters, return
// launch arguments, or infer a machine from a display name, path or address.
func (h *handler) acpExecutors(ctx context.Context, tenant string, parent Session, base acpExecutor) ([]acpExecutor, error) {
	space, cfg, err := h.acpSpace(ctx, tenant, parent.AgentID, "")
	if err != nil {
		return nil, err
	}
	if space.ID != base.SpaceID {
		return nil, ErrConflict
	}
	base.Generation = space.WorkspaceGeneration
	run, _ := ctx.Value(computerRunKey{}).(string)
	caller, err := h.computerStore().ResolveRunComputer(ctx, tenant, space.ID, run, "")
	if err == nil {
		base.CallerComputerID = caller.ID
		// An SSH or managed provider can use a runner as a relay. Its node
		// does not identify the remote machine that executes commands.
		if caller.Provider == computers.Server || caller.Provider == computers.RemoteAgent {
			var registered string
			if err := h.deps.Gorm.WithContext(ctx).Table("runtime_nodes").Select("id").Where("id=? AND (tenant_id=? OR is_shared=TRUE) AND kind<>'local'", caller.RuntimeNodeID, tenant).Scan(&registered).Error; err != nil {
				return nil, err
			}
			base.CallerNodeID = registered
		}
	}
	exec, err := resolveACPHost(ctx, h, tenant, parent.AgentID, "")
	if err == nil {
		base.ComputerID = exec.computer.ID
		var node struct {
			Name   string `gorm:"column:name"`
			Status string `gorm:"column:status"`
		}
		if err := h.deps.Gorm.WithContext(ctx).Table("runtime_nodes").Select("name,status").Where("id=? AND (tenant_id=? OR is_shared=TRUE)", exec.nodeID, tenant).Scan(&node).Error; err != nil {
			return nil, err
		}
		if node.Status != "" {
			base.NodeID = exec.nodeID
			base.Device = node.Name
			if caller.IsServer() {
				base.CallerNodeID = exec.nodeID
			}
			if h.hub != nil {
				_, err = h.hub.get(exec.nodeID)
				base.Online = err == nil
			}
			if node.Status == "draining" {
				base.Reason = "runtime node is draining"
			}
		}
	}
	if base.NodeID == "" {
		base.Reason = "no accessible registered ACP host"
	} else if !base.Online {
		base.Reason = "runtime node is offline"
	}
	// Space projects live on the server workspace even when a different tool
	// computer is selected. A conversation without a project has no project host.
	if base.ProjectID != "" && space.RuntimeNodeID != nil {
		base.ProjectNodeID = *space.RuntimeNodeID
	}
	base.SameDeviceAsCaller = acpDeviceRelation(base.NodeID, base.CallerNodeID)
	base.SameDeviceAsProject = acpDeviceRelation(base.NodeID, base.ProjectNodeID)
	if base.ProjectID != "" && base.SameDeviceAsProject != "same" {
		base.Reason = "project device is different or unknown"
		base.WorkingDir = ""
	}
	section, _ := cfg["acp"].(map[string]any)
	out := []acpExecutor{}
	for id, setup := range parseACPConfig(section).Agents {
		if !setup.Enabled {
			continue
		}
		item := base
		profile := acpProfileForSetup(setup)
		item.ProfileID = id
		item.Name = profile.DisplayName
		item.Description = profile.Description
		item.Capabilities = []string{"text"}
		if _, err := acpRuntimeProfile(section, id); err != nil {
			item.Reason = "profile configuration incomplete"
		}
		if h.acp != nil {
			h.acp.observedCapabilities(tenant, &item)
		}
		item.Reachable = item.Online && item.Reason == ""
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ProfileID < out[j].ProfileID })
	return out, nil
}

func (m *acpRuntimeManager) observedCapabilities(tenant string, item *acpExecutor) {
	m.mu.Lock()
	var runtimes []*acpLiveRuntime
	for _, rt := range m.runtimes {
		if rt.tenantID == tenant && rt.spaceID == item.SpaceID && rt.profileID == item.ProfileID && rt.runner != nil && rt.runner.nodeID == item.NodeID {
			runtimes = append(runtimes, rt)
		}
	}
	m.mu.Unlock()
	item.Busy = m.hasInFlightProfileStart(tenant, item.SpaceID, item.ProfileID)
	seen := map[string]bool{}
	for _, rt := range runtimes {
		select {
		case <-rt.done:
			continue
		default:
		}
		rt.mu.Lock()
		item.Busy = item.Busy || rt.currentRunID != ""
		if rt.state["authRequired"] == true {
			item.Reason = "ACP authentication required"
		}
		if rt.loadSupported {
			seen["loadSession"] = true
		}
		caps, _ := rt.state["promptCapabilities"].(map[string]any)
		for _, key := range []string{"image", "audio", "embeddedContext"} {
			if caps[key] == true {
				seen[key] = true
			}
		}
		rt.mu.Unlock()
	}
	for key := range seen {
		item.Capabilities = append(item.Capabilities, key)
	}
	sort.Strings(item.Capabilities)
}

func (h *handler) authorizeACPTask(ctx context.Context, tenant, agent, session string) (Session, acpExecutor, error) {
	var empty acpExecutor
	run, _ := ctx.Value(computerRunKey{}).(string)
	if run == "" || toolDisabled(ctx, "delegate_agent") || toolDisabled(ctx, "acp_task") {
		return Session{}, empty, ErrNotFound
	}
	sess, err := h.store.GetSession(ctx, tenant, agent, session)
	if err != nil {
		return sess, empty, err
	}
	if sess.ActiveRunID == nil || *sess.ActiveRunID != run {
		return sess, empty, ErrConflict
	}
	a, err := h.store.GetAgent(ctx, tenant, agent)
	if err != nil {
		return sess, empty, err
	}
	sandbox, err := h.agentSandboxRequired(ctx, tenant, agent)
	if err != nil {
		return sess, empty, err
	}
	if sandbox || !parseCloudConfig(a.Config).EnableTools {
		return sess, empty, errors.New("ACP delegation unavailable for this agent")
	}
	base, err := h.store.acpTaskScope(ctx, tenant, sess)
	return sess, base, err
}

func (task acpTask) executor() acpExecutor {
	var e acpExecutor
	_ = json.Unmarshal([]byte(task.Target), &e)
	return e
}
