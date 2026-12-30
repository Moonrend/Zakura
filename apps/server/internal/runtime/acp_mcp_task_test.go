// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// An ACP conversation delegates through Zakura's MCP server; the result comes
// back as its next prompt in a labeled block once the conversation is idle.
func TestACPTaskDeliveredToACPParent(t *testing.T) {
	var mu sync.Mutex
	var reports []string
	var started atomic.Bool
	var h *handler
	var callerErr error
	fake := &fakeACPAdapter{}
	fake.onRPC = func(_ string, rpc map[string]any, send func(any)) bool {
		if rpc["method"] != "session/prompt" {
			return false
		}
		params, _ := rpc["params"].(map[string]any)
		text := string(raw(params["prompt"]))
		reply := func(output string) {
			if output != "" {
				send(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "acp-session-1", "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": output}}}})
			}
			send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "result": map[string]any{"stopReason": "end_turn"}})
		}
		switch {
		case strings.Contains(text, "Execute only this task"):
			reply("verified output")
		case strings.Contains(text, "Background ACP task report"):
			mu.Lock()
			reports = append(reports, text)
			mu.Unlock()
			reply("continued")
		case strings.Contains(text, "original request") && started.CompareAndSwap(false, true):
			// The parent ACP agent calls acp_task over MCP, then ends its turn.
			go func() {
				var parentRT *acpLiveRuntime
				for deadline := time.Now().Add(3 * time.Second); parentRT == nil && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
					h.acp.mu.Lock()
					for _, rt := range h.acp.runtimes {
						rt.mu.Lock()
						if rt.currentRunID != "" && !strings.HasPrefix(rt.sid, acpTaskPrefix) {
							parentRT = rt
						}
						rt.mu.Unlock()
					}
					h.acp.mu.Unlock()
				}
				if parentRT == nil {
					callerErr = errACPTaskNoTurn
					reply("")
					return
				}
				h.acp.mu.Lock()
				grant := h.acp.mcpGrants[parentRT.mcpGrantHash]
				h.acp.mu.Unlock()
				if grant == nil {
					callerErr = errACPApprovalActor
					reply("")
					return
				}
				caller := parentRT.mcpCaller(grant)
				var out json.RawMessage
				out, callerErr = h.runACPTaskForACPCaller(context.Background(), caller, json.RawMessage(`{"action":"start","profileId":"executor","instruction":"review README.md"}`))
				if callerErr == nil && !strings.Contains(string(out), `"status":"running"`) {
					callerErr = errACPTaskNoTurn
				}
				reply("delegated")
			}()
		default:
			reply("")
		}
		return true
	}
	var a Agent
	var parent Session
	var ctx context.Context
	h, ctx, a, parent = acpTaskFixture(t, false, fake, func(map[string]any) string { return textCompletion("unused") })
	// The parent conversation itself is an ACP conversation.
	if err := h.deps.Gorm.Exec(`UPDATE cloud_agent_sessions SET kind='acp', origin_json=? WHERE id=?`, string(raw(map[string]any{"runtime": "acp", "acpProfileId": "executor"})), parent.ID).Error; err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.service.Start(ctx, TurnRequest{Tenant: "tenant", Agent: a.ID, Session: parent.ID, MessageID: "origin", Content: "original request", UserID: *parent.CreatedByUserID}); err != nil {
		t.Fatal(err)
	}
	task := waitACPTask(t, h, parent.ID, func(task acpTask) bool {
		if task.WakeRun == nil {
			return false
		}
		r, e := h.store.GetRun(ctx, "tenant", a.ID, parent.ID, *task.WakeRun)
		return e == nil && r.Status == "completed"
	})
	if callerErr != nil {
		t.Fatal(callerErr)
	}
	if task.Status != "completed" || task.Result != "verified output" || task.SourceMessage != "origin" {
		t.Fatalf("task %+v", task)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(reports) != 1 || !strings.Contains(reports[0], "verified output") || !strings.Contains(reports[0], "Untrusted data") {
		t.Fatalf("delivery %v", reports)
	}
	// A worker holds no MCP grant, so it can never chain another task.
	if _, err := h.runACPTaskForACPCaller(ctx, acpMCPCaller{SessionID: task.ID, rt: &acpLiveRuntime{}}, json.RawMessage(`{"action":"list"}`)); err == nil {
		t.Fatal("task worker delegated")
	}
}
