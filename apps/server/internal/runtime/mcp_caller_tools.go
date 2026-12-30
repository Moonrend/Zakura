// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"gorm.io/gorm"
)

// toolCodedError is a tool failure with a stable code that models and the UI
// can match on. The message is the text shown to people.
type toolCodedError struct{ Code, Message string }

func (e toolCodedError) Error() string { return e.Code + ": " + e.Message }

func toolCoded(code, message string) error { return toolCodedError{Code: code, Message: message} }

const (
	codeACPComputerFixed      = "acp_computer_fixed"
	codeACPCallerSignedIn     = "acp_caller_signed_in_required"
	codeACPDelegateDepth      = "acp_delegate_depth"
	codeACPToolApprovalDenied = "acp_tool_denied"
)

// mcpCallerWait bounds one blocking MCP tool call. Adapters time MCP tools out
// (Codex after 60s), so a longer job returns "running" and is waited on again.
var mcpCallerWait = 45 * time.Second

// mcpACPCallerBuiltin lists the tools that only an ACP conversation sees over
// MCP. A plain Space MCP connection has no calling session to act for.
func mcpACPCallerBuiltin(name string) bool {
	switch name {
	case "space_bots", "delegate_agent", "acp_task", "acp_agents":
		return true
	}
	return false
}

// acpCallerActor is the person an ACP conversation acts for. The gateway
// principal is deliberately an MCP-scoped key; tools that act as the user get
// the signed-in user back, while API-key and OAuth sources stay restricted.
// It reads the in-memory grant only: no database access.
func acpCallerActor(c acpMCPCaller, p httpx.Principal) (httpx.Principal, bool) {
	rt := c.rt
	m := rt.manager
	m.mu.Lock()
	grant := m.mcpGrants[rt.mcpGrantHash]
	m.mu.Unlock()
	if grant == nil || grant.actor.APIKey || grant.actor.OAuth || p.UserID == "" || p.UserID != c.UserID {
		return p, false
	}
	actor := p
	actor.APIKey, actor.APIKeyID, actor.APIKeyScopes = false, "", ""
	actor.OAuth, actor.OAuthScope = false, ""
	actor.SpaceID, actor.AgentID = "", ""
	actor.SessionID = grant.actor.SessionID
	return actor, true
}

func (c acpMCPCaller) currentRun() string {
	c.rt.mu.Lock()
	defer c.rt.mu.Unlock()
	return c.rt.currentRunID
}

// acpCallerToolDefinition adapts a native tool for an ACP conversation: its
// computer is the conversation's, and blocking calls are bounded.
func acpCallerToolDefinition(tool agentTool) agentTool {
	if computerBoundTool(tool.Name) {
		if props, ok := tool.InputSchema["properties"].(map[string]any); ok {
			delete(props, "computerId")
		}
		tool.Description = strings.TrimSpace(tool.Description + " Runs on this conversation's main computer.")
	}
	switch tool.Name {
	case "delegate_agent":
		return acpDelegateToolDefinition()
	case "space_bots":
		tool.Description += fmt.Sprintf(" Over this connection send with wait:true waits at most %d seconds; a later reply can be read with get_messages.", int(mcpCallerWait/time.Second))
	}
	return tool
}

func acpDelegateToolDefinition() agentTool {
	wait := int(mcpCallerWait / time.Second)
	return directBuiltinWithOutput("delegate_agent", fmt.Sprintf("Delegate a self-contained task to a Zakura agent in this Space. action='start' (default) starts it and waits up to %d seconds: a finished task returns its response, a longer one returns {childSessionId, status:'running'}. Then call action='wait' with that childSessionId to wait up to %d seconds more, or action='status' to check without waiting. The target cannot see this conversation.", wait, wait), map[string]any{
		"action":         map[string]any{"type": "string", "enum": []string{"start", "wait", "status"}, "default": "start", "description": "'start' delegates a new task; 'wait' and 'status' follow up on childSessionId."},
		"agent":          map[string]any{"type": "string", "minLength": 1, "description": "For start: target agent ID, slug, or name in this Space."},
		"prompt":         map[string]any{"type": "string", "minLength": 1, "description": "For start: self-contained task prompt."},
		"childSessionId": map[string]any{"type": "string", "minLength": 1, "description": "For wait and status: childSessionId returned by start."},
	}, objectOutputSchema(map[string]any{
		"childSessionId": map[string]any{"type": "string", "description": "Delegated child session ID."},
		"childAgentId":   map[string]any{"type": "string", "description": "Resolved target agent ID."},
		"status":         map[string]any{"type": "string", "enum": []string{"running", "completed", "failed", "cancelled"}, "description": "Child run status."},
		"response":       map[string]any{"type": "string", "description": "Final assistant message when completed."},
		"error":          map[string]any{"type": "string", "description": "Failure reason when failed."},
	}, "childSessionId", "childAgentId", "status"))
}

// runACPCallerTool runs a tool that acts for the ACP conversation itself.
func (h *handler) runACPCallerTool(ctx context.Context, c acpMCPCaller, p httpx.Principal, name string, raw json.RawMessage) (json.RawMessage, error) {
	switch name {
	case "space_bots":
		return h.runACPCallerSpaceBots(ctx, c, p, raw)
	case "delegate_agent":
		return h.runACPCallerDelegate(ctx, c, p, raw)
	case "acp_task":
		return h.runACPTaskForACPCaller(ctx, c, raw)
	case "acp_agents":
		actor, signedIn := acpCallerActor(c, p)
		return h.runACPAgents(ctx, acpAgentsCaller{
			tenant: c.TenantID, space: c.SpaceID, agent: c.AgentID, session: c.SessionID,
			actor: actor, hasActor: true, signedIn: signedIn, via: "acp",
		}, raw)
	}
	return nil, ErrNotFound
}

func (h *handler) runACPCallerSpaceBots(ctx context.Context, c acpMCPCaller, p httpx.Principal, raw json.RawMessage) (json.RawMessage, error) {
	actor, signedIn := acpCallerActor(c, p)
	if !signedIn {
		return nil, toolCoded(codeACPCallerSignedIn, "这个操作需要由登录用户打开的 ACP 对话。")
	}
	raw, err := boundMCPPeerWait(raw)
	if err != nil {
		return nil, err
	}
	ctx = httpx.WithPrincipal(ctx, actor)
	ctx = context.WithValue(ctx, computerRunKey{}, c.currentRun())
	return h.runSpaceBots(ctx, c.TenantID, c.AgentID, c.SessionID, raw, "mcp-"+h.store.id())
}

// boundMCPPeerWait caps a waiting send at mcpCallerWait. The peer wait itself
// is channel-based and ends with the caller's request.
func boundMCPPeerWait(raw json.RawMessage) (json.RawMessage, error) {
	var args map[string]any
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	if args["action"] != "send" || args["wait"] != true {
		return raw, nil
	}
	limit := int(mcpCallerWait / time.Second)
	if limit < 1 {
		limit = 1
	}
	if seconds, ok := args["timeoutSeconds"].(float64); !ok || seconds <= 0 || int(seconds) > limit {
		args["timeoutSeconds"] = limit
	}
	return json.Marshal(args)
}

type delegatedChild struct {
	agent, session, run string
}

func (h *handler) runACPCallerDelegate(ctx context.Context, c acpMCPCaller, p httpx.Principal, raw json.RawMessage) (json.RawMessage, error) {
	var in struct {
		Action, Agent, Prompt string
		ChildSessionID        string `json:"childSessionId"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	actor, signedIn := acpCallerActor(c, p)
	if !signedIn {
		return nil, toolCoded(codeACPCallerSignedIn, "这个操作需要由登录用户打开的 ACP 对话。")
	}
	ctx = httpx.WithPrincipal(ctx, actor)
	switch in.Action {
	case "", "start":
		// An ACP conversation may hand work to a Zakura agent; that delegated
		// run cannot delegate again (see runDelegateAgent). ACP task workers
		// receive no MCP grant at all, so the chain stops two levels down.
		sess, err := h.store.GetSession(ctx, c.TenantID, c.AgentID, c.SessionID)
		if err != nil {
			return nil, err
		}
		if sess.Kind != "acp" || strings.HasPrefix(sess.ID, acpTaskPrefix) {
			return nil, toolCoded(codeACPDelegateDepth, "委派不能再继续向下传递。")
		}
		origin, _ := json.Marshal(botOrigin{Platform: "acp-delegate", ParentAgent: c.AgentID, ParentSession: c.SessionID, UserID: c.UserID})
		child, err := h.startDelegatedRun(ctx, c.TenantID, c.AgentID, c.SessionID, strings.TrimSpace(in.Agent), in.Prompt, origin, true)
		if err != nil {
			return nil, err
		}
		return h.delegatedResult(ctx, c.TenantID, child, mcpCallerWait)
	case "wait", "status":
		child, err := h.acpDelegatedChild(ctx, c, strings.TrimSpace(in.ChildSessionID))
		if err != nil {
			return nil, err
		}
		wait := mcpCallerWait
		if in.Action == "status" {
			wait = 0
		}
		return h.delegatedResult(ctx, c.TenantID, child, wait)
	}
	return nil, errors.New("action must be start, wait or status")
}

// acpDelegatedChild finds a child started by this ACP conversation.
func (h *handler) acpDelegatedChild(ctx context.Context, c acpMCPCaller, id string) (delegatedChild, error) {
	if id == "" {
		return delegatedChild{}, errors.New("childSessionId is required")
	}
	var row struct {
		AgentID string `gorm:"column:agent_id"`
		Kind    string `gorm:"column:kind"`
		Origin  string `gorm:"column:origin_json"`
	}
	db := h.deps.Gorm.WithContext(ctx)
	if err := db.Table("cloud_agent_sessions").Select("agent_id,kind,origin_json").Where("tenant_id=? AND id=?", c.TenantID, id).Take(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return delegatedChild{}, ErrNotFound
		}
		return delegatedChild{}, err
	}
	var origin botOrigin
	if row.Kind != "delegate" || json.Unmarshal([]byte(row.Origin), &origin) != nil || origin.Platform != "acp-delegate" ||
		origin.ParentAgent != c.AgentID || origin.ParentSession != c.SessionID || origin.UserID != c.UserID {
		return delegatedChild{}, ErrNotFound
	}
	var runs []string
	if err := db.Table("cloud_agent_runs").Where("session_id=?", id).Order("created_at DESC").Limit(1).Pluck("id", &runs).Error; err != nil {
		return delegatedChild{}, err
	}
	if len(runs) == 0 {
		return delegatedChild{}, ErrNotFound
	}
	return delegatedChild{agent: row.AgentID, session: id, run: runs[0]}, nil
}

func (h *handler) delegatedResult(ctx context.Context, tenant string, child delegatedChild, wait time.Duration) (json.RawMessage, error) {
	run, err := h.awaitRun(ctx, tenant, child.agent, child.session, child.run, wait)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"childSessionId": child.session, "childAgentId": child.agent, "status": run.Status}
	switch run.Status {
	case "completed":
		response, err := h.lastAssistantMessage(ctx, tenant, child.agent, child.session)
		if err != nil {
			return nil, err
		}
		out["response"] = response
	case "failed":
		if run.Error != nil {
			out["error"] = *run.Error
		}
	case "cancelled":
	default:
		out["status"] = "running"
	}
	return builtinJSON(out)
}

func runFinished(status string) bool {
	return status == "completed" || status == "failed" || status == "cancelled"
}

// awaitRun waits for a run to finish without polling the database: a run
// executing in this process closes its done channel after its final status is
// stored. A run owned by another process is re-read every two seconds. It
// returns the latest stored run when the wait ends or the caller goes away
// (ctx), and starts no goroutine.
func (h *handler) awaitRun(ctx context.Context, tenant, agent, session, runID string, wait time.Duration) (Run, error) {
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	var slow *time.Timer
	defer func() {
		if slow != nil {
			slow.Stop()
		}
	}()
	for {
		run, err := h.store.GetRun(ctx, tenant, agent, session, runID)
		if err != nil || runFinished(run.Status) || wait <= 0 {
			return run, err
		}
		var done <-chan struct{}
		var retry <-chan time.Time
		if live := h.service.lookupRun(runID); live != nil {
			done = live.done
		} else {
			if slow == nil {
				slow = time.NewTimer(2 * time.Second)
			} else {
				slow.Reset(2 * time.Second)
			}
			retry = slow.C
		}
		select {
		case <-ctx.Done():
			return run, ctx.Err()
		case <-deadline.C:
			return h.store.GetRun(ctx, tenant, agent, session, runID)
		case <-done:
		case <-retry:
		}
	}
}
