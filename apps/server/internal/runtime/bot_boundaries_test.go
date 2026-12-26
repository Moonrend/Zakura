// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

func TestBotMainNewPreservesOldTasksAndPrivateHistory(t *testing.T) {
	h, ctx, main := botWorkHarness(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, textCompletion("private worker result"))
	})
	p, _ := httpx.PrincipalFrom(ctx)
	o := sessionBotOrigin(main)
	task := taskCommand(t, h, ctx, main, botWorkCommand{Action: "start", RequestID: "one", Content: "private report"})
	fresh, err := h.openBotThread(ctx, p, main.AgentID, o.BindingID, "", true)
	if err != nil || fresh.ID == main.ID || !sessionBotOrigin(fresh).BotMode {
		t.Fatalf("new main: %v %v", fresh, err)
	}
	reentered, err := h.openBotMain(ctx, p, main.AgentID, o.BindingID, "")
	if err != nil || reentered.ID != fresh.ID {
		t.Fatalf("re-entry: %v %v", reentered, err)
	}
	awaitWork(t, h, ctx, main, "completed", 1)
	if tasks, err := h.store.botTasks(ctx, "tenant", fresh, ""); err != nil || len(tasks) != 0 {
		t.Fatalf("tasks leaked: %v %v", tasks, err)
	}
	for _, caller := range []context.Context{ctx, context.Background()} {
		list, err := h.runListSessions(caller, "tenant", main.AgentID, nil)
		if err != nil || strings.Contains(string(list), task.ID) || strings.Contains(string(list), main.ID) {
			t.Fatalf("private list: %s %v", list, err)
		}
		found, err := h.runSearchSessions(caller, "tenant", main.AgentID, map[string]any{"query": "private"})
		if err != nil || strings.Contains(string(found), task.ID) || strings.Contains(string(found), main.ID) {
			t.Fatalf("private search: %s %v", found, err)
		}
	}
}

func TestBotMainRejectsUntrustedFilesAndDeniedFallback(t *testing.T) {
	h, ctx, main := botWorkHarness(t, func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, textCompletion("denied reply")) })
	if _, _, err := h.service.Start(ctx, TurnRequest{Tenant: "tenant", Agent: main.AgentID, Session: main.ID, Content: "read", Attachments: raw([]any{map[string]string{"id": "missing", "path": "/workspace/private"}})}); err == nil {
		t.Fatal("untrusted attachment accepted")
	}
	if _, err := h.readAgentAttachment(withBotFileOrigin(ctx, main), "tenant", main.AgentID, "/workspace/private", 1024); err != ErrNotFound {
		t.Fatalf("workspace read: %v", err)
	}
	if err := h.deps.Gorm.Table("spaces").Where("id=?", sessionBotOrigin(main).SpaceID).Update("config_json", `{"approvals":{"policy":"allow_all","alwaysDeny":["chat_reply"]}}`).Error; err != nil {
		t.Fatal(err)
	}
	run, _, err := h.service.StartTurn(ctx, "tenant", main.AgentID, main.ID, "hello", nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		current, err := h.store.GetRun(ctx, "tenant", main.AgentID, main.ID, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		if current.Status == "running" {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		var n int64
		if err := h.deps.Gorm.Table("cloud_agent_events").Where("session_id=? AND type='bot_message'", main.ID).Count(&n).Error; err != nil || n != 0 || current.Status != "failed" {
			t.Fatalf("fallback bypassed policy: %v, %d, %v", current, n, err)
		}
		return
	}
	t.Fatal("denied turn still running")
}

func TestPeerHistoryWindowAndAlternateSendPermissions(t *testing.T) {
	h, ctx, a, b, main := peerFixture(t, func(map[string]any) string { return textCompletion("unused") })
	scope, err := h.store.peerScopeFor(ctx, "tenant", main, sessionBotOrigin(main))
	if err != nil {
		t.Fatal(err)
	}
	id, err := h.store.ensurePeerInbox(ctx, "tenant", b, a.ID, scope)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"assistant_message", "tool_call_result", "bot_message"} {
		if _, err := h.store.AppendEvent(ctx, "tenant", a.ID, id, kind, nil, map[string]string{"content": kind, "resultText": kind}); err != nil {
			t.Fatal(err)
		}
	}
	history, err := h.runGetMessages(ctx, "tenant", a.ID, main.ID, raw(map[string]any{"peer_agent": b.ID, "around_seq": 2}))
	if err != nil || strings.Contains(string(history), "assistant_message") || strings.Contains(string(history), "tool_call_result") || !strings.Contains(string(history), "bot_message") {
		t.Fatalf("peer window: %s %v", history, err)
	}
	args := raw(map[string]any{"action": "send", "target": b.ID, "message": "test", "conclude": true})
	disabled := context.WithValue(ctx, disabledToolsKey{}, map[string]bool{"bot_talk": true})
	if _, err := h.runSpaceBots(disabled, "tenant", a.ID, main.ID, args, "via-disabled"); err == nil {
		t.Fatal("disabled bot_talk bypassed via space_bots")
	}
	if err := h.deps.Gorm.Table("spaces").Where("id=?", a.SpaceID).Update("config_json", `{"approvals":{"policy":"allow_all","alwaysDeny":["bot_talk"]}}`).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := h.runSpaceBots(ctx, "tenant", a.ID, main.ID, args, "via-denied"); err == nil {
		t.Fatal("denied bot_talk bypassed via space_bots")
	}
	if err := h.deps.Gorm.Table("agent_channel_bindings").Where("agent_id=?", b.ID).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := h.runBotTalk(ctx, "tenant", a.ID, main.ID, "revoked", args); err == nil {
		t.Fatal("disabled recipient accepted delivery")
	}
}
