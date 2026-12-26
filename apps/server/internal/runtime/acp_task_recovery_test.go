// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/computers"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

func TestACPTaskDeviceInventory(t *testing.T) {
	h, ctx, a, parent := acpTaskFixture(t, false, nil, func(map[string]any) string { return textCompletion("unused") })
	run, err := h.store.StartRun(ctx, "tenant", a.ID, parent.ID, "request", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx = context.WithValue(ctx, computerRunKey{}, run.ID)
	now := runtimeTimeString(h.store.now())
	// Same name, different registration. Changing the session default must not
	// change the node captured for this run.
	if err := h.deps.Gorm.Exec(`INSERT INTO runtime_nodes(id,tenant_id,name,slug,kind,status,token_hash,capabilities_json,host_info_json,storage_root,labels_json,is_shared,created_at,updated_at) VALUES('second','tenant','Desk','desk2','computer','offline','token2','{}','{}','/srv/zakura','{}',false,?,?)`, now, now).Error; err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		id, node, relation string
		provider           computers.Provider
	}{{"remote", "second", "different", computers.RemoteAgent}, {"another", "node", "same", computers.RemoteAgent}, {"ssh", "", "unknown", computers.SSH}} {
		c := computers.Computer{ID: test.id, Name: "Desk", TenantID: "tenant", SpaceID: a.SpaceID, Provider: test.provider, RuntimeNodeID: test.node, IdleSeconds: 60, MaxLifetimeSeconds: 300}
		if err := h.computerStore().Create(ctx, c, "sealed"); err != nil {
			t.Fatal(err)
		}
		if err := h.deps.Gorm.Table("run_computer_targets").Where("run_id=?", run.ID).Update("computer_id", c.ID).Error; err != nil {
			t.Fatal(err)
		}
		out, err := h.runACPTask(ctx, "tenant", a.ID, parent.ID, "list", raw(map[string]string{"action": "list"}))
		if err != nil {
			t.Fatal(err)
		}
		var list struct{ Executors []acpExecutor }
		if json.Unmarshal(out, &list) != nil || len(list.Executors) != 2 {
			t.Fatalf("invalid catalog %s", out)
		}
		for _, e := range list.Executors {
			if e.SameDeviceAsCaller != test.relation || e.CallerComputerID != c.ID || e.SameDeviceAsProject != "same" || e.Online || e.Reachable {
				t.Fatalf("%s: %+v", test.id, e)
			}
		}
	}
	if acpDeviceRelation("", "") != "unknown" || acpDeviceRelation("node", "") != "unknown" {
		t.Fatal("unknown device inferred")
	}
}

func TestACPTaskRestartAndSingleWake(t *testing.T) {
	for _, dispatched := range []int{0, 1} {
		t.Run(fmt.Sprint(dispatched), func(t *testing.T) {
			var turns atomic.Int32
			h, ctx, a, parent := acpTaskFixture(t, true, nil, func(req map[string]any) string { turns.Add(1); return textCompletion("recovered") })
			source, err := h.store.StartRun(ctx, "tenant", a.ID, parent.ID, "request", nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			task := acpTask{ID: acpTaskPrefix + "crash", TenantID: "tenant", AgentID: a.ID, ParentID: parent.ID, UserID: *parent.CreatedByUserID, SourceRun: source.ID, SourceMessage: "source", CallID: "call", Attempt: 1, Instruction: "review", Status: "running", Dispatched: dispatched, CreatedAt: runtimeTimeString(h.store.now()), Options: `{"disabledTools":["shell_exec"]}`, Target: string(raw(acpExecutor{SpaceID: a.SpaceID, ProjectID: "p1", Project: "one", ProfileID: "executor"}))}
			worker, err := h.store.StartRunWith(ctx, "tenant", a.ID, task.ID, runStartSpec{acpDispatch: &task, Content: task.Instruction})
			if err != nil {
				t.Fatal(err)
			}
			if n, err := h.store.RecoverRuns(ctx); err != nil || n != 2 {
				t.Fatalf("recovery %d %v", n, err)
			}
			if err = h.store.FinishRun(ctx, "tenant", a.ID, task.ID, worker.ID, "completed", nil, nil); !errors.Is(err, ErrConflict) {
				t.Fatal(err)
			}
			if err = h.deps.Gorm.Table("space_projects").Where("id=?", "p1").Update("slug", "replaced").Error; err != nil {
				t.Fatal(err)
			}
			h.service.wakeACPTasks(ctx, "")
			if turns.Load() != 0 {
				t.Fatal("woke wrong project")
			}
			if err = h.deps.Gorm.Table("space_projects").Where("id=?", "p1").Update("slug", "one").Error; err != nil {
				t.Fatal(err)
			}
			var wg sync.WaitGroup
			for i := 0; i < 6; i++ {
				wg.Add(1)
				go func() { defer wg.Done(); h.service.wakeACPTasks(ctx, "") }()
			}
			wg.Wait()
			got := waitACPTask(t, h, parent.ID, func(t acpTask) bool {
				if t.WakeRun == nil {
					return false
				}
				r, e := h.store.GetRun(ctx, "tenant", a.ID, parent.ID, *t.WakeRun)
				return e == nil && r.Status == "completed"
			})
			if got.Status != "failed" || got.Error != "server restarted" || got.retryable() != (dispatched == 0) || turns.Load() != 1 || got.RunID != worker.ID {
				t.Fatalf("unexpected receipt %+v", got)
			}
			var count int64
			if err = h.deps.Gorm.Table("cloud_agent_events").Where("session_id=? AND type='run_start' AND run_id=? AND payload_json LIKE ?", parent.ID, *got.WakeRun, "%shell_exec%").Count(&count).Error; err != nil || count != 1 {
				t.Fatal("wake lost restrictions", err)
			}
		})
	}
}

func TestACPTaskRetryBudgetAndIsolation(t *testing.T) {
	var calls atomic.Int32
	h, ctx, a, parent := acpTaskFixture(t, false, nil, func(req map[string]any) string {
		n := calls.Add(1)
		if n%2 == 0 {
			return textCompletion("done")
		}
		if n == 1 {
			return toolCallCompletion("dispatch", "acp_task", map[string]string{"action": "start", "profileId": "executor", "instruction": "inspect"})
		}
		text := extractAllMessagesText(req)
		pos := strings.LastIndex(text, `"taskId":"`)
		if pos < 0 {
			t.Error("missing receipt")
			return textCompletion("stop")
		}
		id, _, _ := strings.Cut(text[pos+len(`"taskId":"`):], `"`)
		if n == 7 {
			return toolCallCompletion("recursion", "acp_task", map[string]string{"action": "start", "profileId": "other", "instruction": "repeat"})
		}
		return toolCallCompletion("retry", "acp_task", map[string]string{"action": "retry", "profileId": "other", "retryOf": id})
	})
	if _, _, err := h.service.Start(ctx, TurnRequest{Tenant: "tenant", Agent: a.ID, Session: parent.ID, Content: "request", UserID: *parent.CreatedByUserID}); err != nil {
		t.Fatal(err)
	}
	last := waitACPTask(t, h, parent.ID, func(task acpTask) bool {
		if task.WakeRun == nil || task.Attempt != maxACPAttempts {
			return false
		}
		r, e := h.store.GetRun(ctx, "tenant", a.ID, parent.ID, *task.WakeRun)
		return e == nil && r.Status == "completed"
	})
	if last.retryable() || last.executor().ProfileID != "other" || last.Instruction != "inspect" || calls.Load() != 8 {
		t.Fatalf("unexpected retry chain %+v calls=%d", last, calls.Load())
	}
	if _, _, err := h.service.StartTurn(ctx, "tenant", a.ID, last.ID, "again", nil, nil, false); !errors.Is(err, ErrNotFound) {
		t.Fatal("replayed worker", err)
	}
	if _, err := h.store.GetSession(httpx.WithPrincipal(ctx, httpx.Principal{TenantID: "tenant", UserID: "user-bob"}), "tenant", a.ID, last.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("other user saw worker", err)
	}
}

func TestACPTaskChildApprovalAndIndependentChat(t *testing.T) {
	fake := &fakeACPAdapter{}
	var promptID any
	fake.onRPC = func(_ string, rpc map[string]any, send func(any)) bool {
		if rpc["method"] == "session/prompt" {
			promptID = rpc["id"]
			return false
		}
		if rpc["id"] == "permission-1" && rpc["method"] == nil {
			if !strings.Contains(string(raw(rpc)), "cancelled") {
				t.Errorf("denial not sent: %s", raw(rpc))
			}
			send(map[string]any{"jsonrpc": "2.0", "id": promptID, "error": map[string]any{"code": -32001, "message": "permission denied"}})
			return true
		}
		return false
	}
	var calls atomic.Int32
	h, ctx, a, parent := acpTaskFixture(t, true, fake, func(req map[string]any) string {
		if calls.Add(1) == 1 {
			return toolCallCompletion("start", "acp_task", map[string]string{"action": "start", "instruction": "review", "profileId": "executor"})
		}
		return textCompletion("available")
	})
	source, _, err := h.service.Start(ctx, TurnRequest{Tenant: "tenant", Agent: a.ID, Session: parent.ID, Content: "request", UserID: *parent.CreatedByUserID})
	if err != nil {
		t.Fatal(err)
	}
	task := waitACPTask(t, h, parent.ID, func(t acpTask) bool { return t.Dispatched == 1 })
	id := waitApproval(t, h.store, task.ID)
	waitForAgentRun(t, h.store, a.ID, parent.ID, source.ID)
	next, _, err := h.service.Start(ctx, TurnRequest{Tenant: "tenant", Agent: a.ID, Session: parent.ID, Content: "second message", UserID: *parent.CreatedByUserID})
	if err != nil {
		t.Fatal(err)
	}
	waitForAgentRun(t, h.store, a.ID, parent.ID, next.ID)
	var payload string
	if err := h.deps.Gorm.Table("cloud_agent_events").Select("payload_json").Where("session_id=? AND type='tool_approval_request'", parent.ID).Scan(&payload).Error; err != nil || !strings.Contains(payload, task.ID) {
		t.Fatalf("missing child approval %q %v", payload, err)
	}
	if err := h.store.settleApproval(ctx, "tenant", a.ID, parent.ID, id, "approved", "user", false); err == nil {
		t.Fatal("parent approval accepted for child")
	}
	if err := h.store.settleApproval(ctx, "tenant", a.ID, task.ID, id, "denied", "user", false); err != nil {
		t.Fatal(err)
	}
	got := waitACPTask(t, h, parent.ID, func(t acpTask) bool { return t.WakeRun != nil })
	if got.Status != "failed" || got.retryable() || !strings.Contains(got.Error, "permission denied") {
		t.Fatalf("unexpected failure %+v", got)
	}
	waitForAgentRun(t, h.store, a.ID, parent.ID, *got.WakeRun)
	if calls.Load() != 4 {
		t.Fatalf("unexpected model turn count %d", calls.Load())
	}
}

func TestACPTaskBotDMRevokedLoginDoesNotResume(t *testing.T) {
	var turns atomic.Int32
	h, ctx, a, fixture := acpTaskFixture(t, true, nil, func(map[string]any) string { turns.Add(1); return textCompletion("unexpected") })
	actor, _ := httpx.PrincipalFrom(ctx)
	actor.SessionID = "original-login"
	now := h.store.now()
	if err := h.deps.Gorm.Exec(`INSERT INTO user_sessions(id,user_id,tenant_id,email,role,token_hash,expires_at,last_seen_at,created_at) VALUES(?,?,'tenant','owner@example.test','owner','test-hash',?,?,?)`, actor.SessionID, actor.UserID, runtimeTimeString(now.Add(time.Hour)), runtimeTimeString(now), runtimeTimeString(now)).Error; err != nil {
		t.Fatal(err)
	}
	ctx = httpx.WithPrincipal(ctx, actor)
	sid, err := h.zakuraBotSession(ctx, actor, a.ID, acpOrigin(fixture).BindingID)
	if err != nil {
		t.Fatal(err)
	}
	source, err := h.store.StartRun(ctx, "tenant", a.ID, sid, "request", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := h.runACPTask(context.WithValue(ctx, computerRunKey{}, source.ID), "tenant", a.ID, sid, "start", raw(map[string]string{"action": "start", "profileId": "executor", "instruction": "review"}))
	if err != nil {
		t.Fatal(err)
	}
	task := waitACPTask(t, h, sid, func(t acpTask) bool { return t.Status == "failed" })
	if task.ActorSessionID != actor.SessionID || strings.Contains(string(out), actor.SessionID) || task.executor().SameDeviceAsProject != "unknown" {
		t.Fatal("invalid login or project context")
	}
	if err := h.deps.Gorm.Exec("UPDATE user_sessions SET revoked_at=? WHERE id=?", runtimeTimeString(now), actor.SessionID).Error; err != nil {
		t.Fatal(err)
	}
	if err := h.store.FinishRun(ctx, "tenant", a.ID, sid, source.ID, "completed", nil, nil); err != nil {
		t.Fatal(err)
	}
	h.service.wakeACPTasks(context.Background(), "")
	var count int64
	if err := h.deps.Gorm.Table("acp_tasks").Where("id=? AND wake_run IS NOT NULL", task.ID).Count(&count).Error; err != nil || count != 0 || turns.Load() != 0 {
		t.Fatal("revoked login resumed", err)
	}
}
