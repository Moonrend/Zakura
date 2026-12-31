// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
)

func TestACPTaskCallbackPaths(t *testing.T) {
	rt := &acpLiveRuntime{sid: acpTaskPrefix + "test", workingDir: "/workspace/one"}
	for in, want := range map[string]string{".": "/workspace/one", "docs/a": "/workspace/one/docs/a", "/workspace/one/./a": "/workspace/one/a"} {
		if got, err := rt.acpCallbackPath(in); err != nil || got != want {
			t.Fatalf("path %q = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "..", "a/../b", "../two", "/workspace", "/workspace/one-more/file", "/workspace/two", "/etc/passwd", `C:\Users\file`, `\\host\dir`, "file:///tmp/file", "x\x00y"} {
		if got, err := rt.acpCallbackPath(in); err == nil {
			t.Errorf("accepted %q as %q", in, got)
		}
	}
	permission := func(path string) map[string]any {
		return map[string]any{"toolCall": map[string]any{"kind": "edit", "locations": []any{map[string]any{"path": path}}}}
	}
	if err := rt.checkACPTaskCallback(context.Background(), "session/request_permission", permission("/workspace/two/x")); err == nil {
		t.Fatal("sibling project permission")
	}
	disabled := context.WithValue(context.Background(), disabledToolsKey{}, map[string]bool{"fs_read": true, "fs_write": true, "shell_exec": true})
	for _, method := range []string{"terminal/create", "fs/write_text_file", "fs/read_text_file", "session/request_permission"} {
		if err := rt.checkACPTaskCallback(disabled, method, permission("ok")); err == nil {
			t.Errorf("accepted disabled callback %s", method)
		}
	}
	// An interactive session resolves a relative path against its own working
	// directory (the adapter's cwd), still inside /workspace.
	rt.sid = "interactive"
	if got, err := rt.acpCallbackPath("docs/a"); err != nil || got != "/workspace/one/docs/a" {
		t.Fatal(got, err)
	}
	if got, err := rt.acpCallbackPath("/workspace/two/a"); err != nil || got != "/workspace/two/a" {
		t.Fatal(got, err)
	}
}

func TestACPTaskLateApprovalAfterCancellation(t *testing.T) {
	var turns atomic.Int32
	h, ctx, a, parent := acpTaskFixture(t, true, &fakeACPAdapter{}, func(map[string]any) string {
		if turns.Add(1) == 1 {
			return toolCallCompletion("start", "acp_task", map[string]string{"action": "start", "instruction": "review", "profileId": "executor"})
		}
		return textCompletion("available")
	})
	source, _, err := h.service.Start(ctx, TurnRequest{Tenant: "tenant", Agent: a.ID, Session: parent.ID, Content: "request", UserID: *parent.CreatedByUserID, Options: json.RawMessage(`{"disabledTools":["fs_write"]}`)})
	if err != nil {
		t.Fatal(err)
	}
	task := waitACPTask(t, h, parent.ID, func(t acpTask) bool { return t.Dispatched == 1 })
	approval := waitApproval(t, h.store, task.ID)
	waitForAgentRun(t, h.store, a.ID, parent.ID, source.ID)
	h.acp.mu.Lock()
	rt := h.acp.runtimes["tenant\x00"+task.ID]
	h.acp.mu.Unlock()
	if rt == nil {
		t.Fatal("missing live adapter")
	}
	callback, err := rt.approvalContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rt.checkACPTaskCallback(callback, "fs/write_text_file", nil) == nil {
		t.Fatal("run restriction lost")
	}
	if servers, err := rt.mcpSessionServers(ctx); err != nil || len(servers) != 0 {
		t.Fatal("unexpected MCP grant", err)
	}
	if _, err := h.runGetMessages(ctx, "tenant", a.ID, parent.ID, raw(map[string]string{"session_id": task.ID})); !errors.Is(err, ErrNotFound) {
		t.Fatalf("worker visible in history: %v", err)
	}
	if err := h.deps.Gorm.Exec("UPDATE agent_channel_bindings SET enabled=FALSE WHERE id=?", acpOrigin(parent).BindingID).Error; err != nil {
		t.Fatal(err)
	}
	if checkToolApprovalAccess(callback) == nil {
		t.Fatal("revoked binding still allowed")
	}
	if err := h.deps.Gorm.Exec("UPDATE agent_channel_bindings SET enabled=TRUE WHERE id=?", acpOrigin(parent).BindingID).Error; err != nil {
		t.Fatal(err)
	}
	if err := checkToolApprovalAccess(callback); err != nil {
		t.Fatal(err)
	}
	if _, err := h.service.Cancel(ctx, "tenant", a.ID, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.activeACPTask(ctx, task.RunID); err == nil {
		t.Fatal("late run still authorized")
	}
	if checkToolApprovalAccess(callback) == nil {
		t.Fatal("pending approval survived cancellation")
	}
	if _, err := rt.approvalContext(ctx); err == nil {
		t.Fatal("late callback accepted")
	}
	if err := h.store.settleApproval(ctx, "tenant", a.ID, task.ID, approval, "approved", "user", false); err == nil {
		t.Fatal("late approval accepted")
	}
	h.service.wakeACPTasks(ctx, "")
	got := waitACPTask(t, h, parent.ID, func(t acpTask) bool { return t.Status == "cancelled" })
	if got.WakeRun != nil || got.retryable() || turns.Load() != 2 {
		t.Fatal("cancelled task resumed")
	}
}
