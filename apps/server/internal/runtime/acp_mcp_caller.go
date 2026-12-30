// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// acpMCPCaller identifies the ACP conversation behind a request that reached
// Zakura's MCP server through an acpm_ grant. It is set only by acpMCPGateway
// from the grant itself, never from request data.
type acpMCPCaller struct {
	TenantID, SpaceID, AgentID, SessionID, ProfileID, UserID, Project, WorkingDir string
	rt                                                                            *acpLiveRuntime
}

type acpMCPCallerKey struct{}

func withACPMCPCaller(ctx context.Context, c acpMCPCaller) context.Context {
	return context.WithValue(ctx, acpMCPCallerKey{}, c)
}

func acpMCPCallerFrom(ctx context.Context) (acpMCPCaller, bool) {
	c, ok := ctx.Value(acpMCPCallerKey{}).(acpMCPCaller)
	return c, ok && c.rt != nil && c.SessionID != ""
}

// acpMCPApprovalTimeout bounds how long a Zakura tool waits for the user.
var acpMCPApprovalTimeout = 5 * time.Minute

var acpMCPApprovalRecheck = 5 * time.Second

const acpZakuraToolProvider = "zakura"

var (
	errACPApprovalTimeout = errors.New("Zakura tool approval timed out")
	errACPApprovalClosed  = errors.New("ACP conversation closed before the Zakura tool was approved")
	errACPApprovalActor   = errors.New("ACP conversation owner changed before the Zakura tool was approved")
)

// requestToolApproval asks the user, in this ACP conversation, whether a
// Zakura tool may run. It uses the same tool_approval_request event and
// approvals endpoint as the adapter's session/request_permission, so the chat
// shows its usual permission card (marked provider "zakura"). It reports
// (true, nil) only for an explicit approval. A denial is (false, nil); a
// timeout, cancellation, runtime close or actor change is (false, error).
func (c acpMCPCaller) requestToolApproval(ctx context.Context, tool string, args json.RawMessage) (bool, error) {
	rt := c.rt
	if rt == nil || rt.manager == nil || rt.manager.h == nil {
		return false, errACPApprovalClosed
	}
	if strings.TrimSpace(tool) == "" {
		return false, errors.New("tool name required")
	}
	if len(args) == 0 || !json.Valid(args) {
		args = json.RawMessage(`{}`)
	}
	store := rt.manager.h.store
	rt.mu.Lock()
	run, turnDone := rt.currentRunID, rt.turnDone
	rt.mu.Unlock()
	if rt.isClosed() {
		return false, errACPApprovalClosed
	}
	if err := c.checkActor(ctx); err != nil {
		return false, err
	}
	timeout := int(acpMCPApprovalTimeout / time.Second)
	if timeout < 1 {
		timeout = 1
	}
	id, err := store.CreateApproval(ctx, c.TenantID, c.AgentID, c.SessionID, run, "", ApprovalRequest{
		ToolName: tool, Args: args, Reason: "policy_ask", TimeoutSeconds: &timeout, SpaceID: c.SpaceID,
		Source: "acp_zakura", Provider: acpZakuraToolProvider, Summary: acpToolArgumentSummary(tool, args),
	})
	if err != nil {
		return false, err
	}
	settled := false
	defer func() {
		if settled {
			return
		}
		// Fail closed: a pending card never outlives the waiting tool call.
		settle, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		_ = store.settleApproval(settle, c.TenantID, c.AgentID, c.SessionID, id, "cancelled", "cancel", false)
	}()
	signal, release := approvalSettledSignal(id)
	defer func() { release() }()
	deadline := time.NewTimer(acpMCPApprovalTimeout)
	defer deadline.Stop()
	// Settlement wakes this waiter directly. The slow recheck only covers a
	// decision written by another server process and the actor revalidation.
	recheck := time.NewTicker(acpMCPApprovalRecheck)
	defer recheck.Stop()
	for {
		row, err := store.getApproval(ctx, c.TenantID, c.AgentID, c.SessionID, id)
		if err != nil {
			return false, err
		}
		switch row.Status {
		case "pending":
		case "approved":
			settled = true
			// The owner must still be authorized when the call proceeds.
			if err := c.checkActor(ctx); err != nil {
				return false, err
			}
			return true, nil
		case "denied":
			settled = true
			return false, nil
		case "timeout":
			settled = true
			return false, errACPApprovalTimeout
		default:
			settled = true
			return false, fmt.Errorf("Zakura tool approval %s", row.Status)
		}
		select {
		case <-signal:
			signal, release = approvalSettledSignal(id)
		case <-recheck.C:
			if err := c.checkActor(ctx); err != nil {
				return false, err
			}
		case <-ctx.Done():
			return false, ctx.Err()
		case <-deadline.C:
			settle, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			_ = store.settleApproval(settle, c.TenantID, c.AgentID, c.SessionID, id, "timeout", "timeout", false)
			cancel()
			settled = true
			return false, errACPApprovalTimeout
		case <-rt.done:
			return false, errACPApprovalClosed
		case <-turnDone: // nil outside a turn: never ready
			return false, errACPApprovalClosed
		}
	}
}

// checkActor revalidates the grant's original actor, as every gateway request does.
func (c acpMCPCaller) checkActor(ctx context.Context) error {
	rt := c.rt
	m := rt.manager
	m.mu.Lock()
	grant := m.mcpGrants[rt.mcpGrantHash]
	m.mu.Unlock()
	if grant == nil || !grant.expires.After(m.h.store.now()) {
		return errACPApprovalActor
	}
	actor, err := rt.currentMCPActor(ctx, grant.actor, grant.persistedActor)
	if err != nil || actor.UserID != c.UserID {
		return errACPApprovalActor
	}
	return nil
}

// acpToolArgumentSummary is a short, display-only "key: value" list.
func acpToolArgumentSummary(tool string, args json.RawMessage) string {
	var object map[string]any
	if json.Unmarshal(args, &object) != nil || len(object) == 0 {
		return tool
	}
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := []string{}
	for _, key := range keys {
		var value string
		switch v := object[key].(type) {
		case string:
			value = v
		default:
			raw, _ := json.Marshal(v)
			value = string(raw)
		}
		value = strings.Join(strings.Fields(value), " ")
		if len([]rune(value)) > 80 {
			value = string([]rune(value)[:80]) + "…"
		}
		parts = append(parts, key+": "+value)
		if len(parts) == 4 {
			break
		}
	}
	return acpTruncate(tool+" ("+strings.Join(parts, ", ")+")", 400)
}

func (rt *acpLiveRuntime) mcpCaller(grant *acpMCPGrant) acpMCPCaller {
	rt.mu.Lock()
	workingDir := rt.workingDir
	rt.mu.Unlock()
	project := ""
	if rest, ok := strings.CutPrefix(workingDir, "/workspace/"); ok {
		project, _, _ = strings.Cut(rest, "/")
	}
	return acpMCPCaller{TenantID: rt.tenantID, SpaceID: rt.spaceID, AgentID: rt.agentID, SessionID: rt.sid, ProfileID: rt.profileID, UserID: grant.actor.UserID, Project: project, WorkingDir: workingDir, rt: rt}
}
