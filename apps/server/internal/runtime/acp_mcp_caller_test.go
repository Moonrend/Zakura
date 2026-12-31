// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"
)

func acpCallerFixture(t *testing.T) (*handler, *acpLiveRuntime, acpMCPCaller) {
	t.Helper()
	h, rt, _ := acpMCPFixture(t)
	rt.workingDir = "/workspace/projects/site"
	if _, err := rt.mcpSessionServers(context.Background()); err != nil || rt.mcpGrantHash == "" {
		t.Fatalf("grant: %v", err)
	}
	h.acp.mu.Lock()
	grant := h.acp.mcpGrants[rt.mcpGrantHash]
	h.acp.mu.Unlock()
	caller := rt.mcpCaller(grant)
	if caller.Project != "site" || caller.WorkingDir != "/workspace/projects/site" || caller.UserID != "acp-user" || caller.SessionID != rt.sid {
		t.Fatalf("caller %#v", caller)
	}
	ctx := withACPMCPCaller(context.Background(), caller)
	if got, ok := acpMCPCallerFrom(ctx); !ok || got.SessionID != rt.sid {
		t.Fatal("caller not carried by context")
	}
	if _, ok := acpMCPCallerFrom(context.Background()); ok {
		t.Fatal("caller invented")
	}
	return h, rt, caller
}

// pendingApproval waits for a still-pending approval card and returns its id.
func pendingApproval(t *testing.T, h *handler, rt *acpLiveRuntime) (string, map[string]any) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		events, err := h.store.ListEvents(context.Background(), "tenant", rt.agentID, rt.sid, 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		for i := len(events) - 1; i >= 0; i-- {
			if events[i].Type == "tool_approval_request" {
				var payload map[string]any
				_ = json.Unmarshal(events[i].Payload, &payload)
				id := payload["requestId"].(string)
				if row, err := h.store.getApproval(context.Background(), "tenant", rt.agentID, rt.sid, id); err == nil && row.Status == "pending" {
					return id, payload
				}
				break
			}
		}
	}
	t.Fatal("no approval card")
	return "", nil
}

func TestACPMCPCallerApprovalDecisions(t *testing.T) {
	h, rt, caller := acpCallerFixture(t)
	args := json.RawMessage(`{"computerId":"main","command":"ls -la /tmp","extra":{"deep":true}}`)
	for _, decision := range []string{"approved", "denied"} {
		result := make(chan error, 1)
		var allowed bool
		go func() {
			var err error
			allowed, err = caller.requestToolApproval(context.Background(), "computer_exec", args)
			result <- err
		}()
		id, card := pendingApproval(t, h, rt)
		if card["provider"] != "zakura" || card["toolName"] != "computer_exec" || !strings.Contains(card["summary"].(string), "command: ls -la /tmp") {
			t.Fatalf("card %#v", card)
		}
		started := time.Now()
		if err := h.store.settleApproval(context.Background(), "tenant", rt.agentID, rt.sid, id, decision, "user", false); err != nil {
			t.Fatal(err)
		}
		if err := <-result; err != nil || allowed != (decision == "approved") {
			t.Fatalf("%s: allowed=%v err=%v", decision, allowed, err)
		}
		// Event-driven: the decision must not wait for the slow recheck.
		if elapsed := time.Since(started); elapsed > time.Second {
			t.Fatalf("%s took %v to reach the waiter", decision, elapsed)
		}
	}
}

func TestACPMCPCallerApprovalFailsClosed(t *testing.T) {
	timeout, recheck := acpMCPApprovalTimeout, acpMCPApprovalRecheck
	t.Cleanup(func() { acpMCPApprovalTimeout, acpMCPApprovalRecheck = timeout, recheck })

	t.Run("timeout", func(t *testing.T) {
		h, rt, caller := acpCallerFixture(t)
		acpMCPApprovalTimeout = 150 * time.Millisecond
		allowed, err := caller.requestToolApproval(context.Background(), "browser_open", json.RawMessage(`{"url":"https://example.test"}`))
		if allowed || !errors.Is(err, errACPApprovalTimeout) {
			t.Fatalf("timeout: %v %v", allowed, err)
		}
		var status string
		if err := h.deps.DB.QueryRow(`SELECT status FROM agent_tool_approvals WHERE session_id=?`, rt.sid).Scan(&status); err != nil || status != "timeout" {
			t.Fatalf("card left %s %v", status, err)
		}
	})
	t.Run("runtime closed", func(t *testing.T) {
		acpMCPApprovalTimeout = time.Minute
		h, rt, caller := acpCallerFixture(t)
		result := make(chan error, 1)
		go func() {
			_, err := caller.requestToolApproval(context.Background(), "computer_exec", nil)
			result <- err
		}()
		id, _ := pendingApproval(t, h, rt)
		close(rt.done)
		if err := <-result; !errors.Is(err, errACPApprovalClosed) {
			t.Fatalf("close: %v", err)
		}
		if row, _ := h.store.getApproval(context.Background(), "tenant", rt.agentID, rt.sid, id); row.Status != "cancelled" {
			t.Fatalf("card left %s", row.Status)
		}
	})
	t.Run("turn cancelled", func(t *testing.T) {
		acpMCPApprovalTimeout = time.Minute
		h, rt, caller := acpCallerFixture(t)
		turn := make(chan struct{})
		rt.mu.Lock()
		rt.turnDone = turn
		rt.mu.Unlock()
		result := make(chan error, 1)
		go func() {
			_, err := caller.requestToolApproval(context.Background(), "computer_exec", nil)
			result <- err
		}()
		pendingApproval(t, h, rt)
		close(turn)
		if err := <-result; !errors.Is(err, errACPApprovalClosed) {
			t.Fatalf("turn: %v", err)
		}
	})
	t.Run("actor removed", func(t *testing.T) {
		acpMCPApprovalTimeout, acpMCPApprovalRecheck = time.Minute, 50*time.Millisecond
		h, rt, caller := acpCallerFixture(t)
		result := make(chan error, 1)
		go func() {
			_, err := caller.requestToolApproval(context.Background(), "computer_exec", nil)
			result <- err
		}()
		pendingApproval(t, h, rt)
		if _, err := h.deps.DB.Exec(`UPDATE tenant_memberships SET status='disabled' WHERE user_id='acp-user'`); err != nil {
			t.Fatal(err)
		}
		if err := <-result; !errors.Is(err, errACPApprovalActor) {
			t.Fatalf("actor: %v", err)
		}
	})
	t.Run("caller cancelled", func(t *testing.T) {
		acpMCPApprovalTimeout = time.Minute
		h, rt, caller := acpCallerFixture(t)
		ctx, cancel := context.WithCancel(context.Background())
		result := make(chan error, 1)
		before := runtime.NumGoroutine()
		go func() {
			_, err := caller.requestToolApproval(ctx, "computer_exec", nil)
			result <- err
		}()
		pendingApproval(t, h, rt)
		cancel()
		if err := <-result; !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel: %v", err)
		}
		for deadline := time.Now().Add(time.Second); runtime.NumGoroutine() > before && time.Now().Before(deadline); {
			time.Sleep(10 * time.Millisecond)
		}
		if leaked := runtime.NumGoroutine() - before; leaked > 0 {
			t.Fatalf("%d goroutines left behind", leaked)
		}
	})
}
