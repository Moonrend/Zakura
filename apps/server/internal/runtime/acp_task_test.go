// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

func waitACPTask(t *testing.T, h *handler, parent string, condition func(acpTask) bool) acpTask {
	t.Helper()
	var task acpTask
	for deadline := time.Now().Add(6 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		task = acpTask{}
		if err := h.deps.Gorm.Table("acp_tasks").Where("parent_id=?", parent).Order("attempt DESC").Limit(1).Scan(&task).Error; err != nil {
			t.Fatal(err)
		}
		if task.ID != "" && condition(task) {
			return task
		}
	}
	var events []string
	h.deps.Gorm.Table("cloud_agent_events").Where("session_id=?", parent).Order("seq").Pluck("payload_json", &events)
	t.Fatalf("task timeout: %+v, events: %s", task, events)
	return task
}

func acpTaskFixture(t *testing.T, bot bool, fake *fakeACPAdapter, model func(map[string]any) string) (*handler, context.Context, Agent, Session) {
	t.Helper()
	h, store, space, p, _ := newInMemoryGroupHarness(t, model)
	ctx := httpx.WithPrincipal(context.Background(), p)
	token := "rnr_acp-task"
	hash := sha256.Sum256([]byte(token))
	now := runtimeTimeString(store.now())
	if err := h.deps.Gorm.Exec(`INSERT INTO runtime_nodes(id,tenant_id,name,slug,kind,status,token_hash,capabilities_json,host_info_json,storage_root,labels_json,is_shared,created_at,updated_at) VALUES('node','tenant','Desk','runner','computer','offline',?,'{}','{}','/srv/zakura','{}',false,?,?)`, hex.EncodeToString(hash[:]), now, now).Error; err != nil {
		t.Fatal(err)
	}
	if err := h.deps.Gorm.Exec(`UPDATE spaces SET runtime_node_id='node',workspace_kind='host',enable_computer=TRUE WHERE id=?`, space.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := h.deps.Gorm.Exec(`INSERT INTO space_projects(id,tenant_id,space_id,slug,name,created_at,updated_at) VALUES('p1','tenant',?,'one','One',?,?)`, space.ID, now, now).Error; err != nil {
		t.Fatal(err)
	}
	a, err := store.CreateAgent(ctx, "tenant", Agent{Name: "Lead", SpaceID: space.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err = h.saveSpaceACP(ctx, "tenant", space.ID, map[string]any{"agents": map[string]any{"executor": map[string]any{"enabled": true, "command": "fake-adapter", "env": map[string]any{"key": "SECRET-DO-NOT-RETURN"}}, "other": map[string]any{"enabled": true, "command": "other-adapter"}, "denied": map[string]any{"enabled": false, "command": "disabled"}}}); err != nil {
		t.Fatal(err)
	}
	var parent Session
	if bot {
		_, bindings, err := h.zakuraSpaceRoster(ctx, p, space.ID)
		if err != nil {
			t.Fatal(err)
		}
		parent, err = store.CreateSession(ctx, "tenant", p.UserID, a.ID, Session{Kind: "system", Project: optionalString("one"), Origin: raw(map[string]any{"platform": "zakurabot", "bindingId": bindings[a.ID], "userId": p.UserID, "spaceId": space.ID, "botMode": true, "projectId": "p1"})})
		if err != nil {
			t.Fatal(err)
		}
	} else {
		parent, err = store.CreateSession(ctx, "tenant", p.UserID, a.ID, Session{Project: optionalString("one")})
		if err != nil {
			t.Fatal(err)
		}
	}
	h.hub = newRunnerHub(h.deps)
	h.acp = newACPRuntimeManager(h)
	h.service.acpRunner = h.runACP
	h.service.postRun = false // Exclude unrelated title and memory model requests from turn counts.
	if fake != nil {
		srv := httptest.NewServer(http.HandlerFunc(h.runnerHubHTTP))
		startACPRunner(t, srv.URL, token, fake)
		t.Cleanup(func() {
			h.acp.closeAll()
			fake.mu.Lock()
			conn := fake.conn
			fake.mu.Unlock()
			if conn != nil {
				_ = conn.Close()
			}
			srv.Close()
		})
		deadline := time.Now().Add(3 * time.Second)
		for {
			if _, err := h.hub.get("node"); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("runner unavailable")
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	return h, ctx, a, parent
}

func TestACPTaskModelDispatchAndContinuation(t *testing.T) {
	for _, tc := range []struct {
		name string
		bot  bool
		mode string
	}{{"agent", false, "success"}, {"bot", true, "success"}, {"offline", false, "offline"}, {"disconnect", true, "disconnect"}, {"timeout", false, "timeout"}} {
		t.Run(tc.name, func(t *testing.T) {
			var prompts, resumes atomic.Int32
			fake := &fakeACPAdapter{}
			fake.onRPC = func(_ string, rpc map[string]any, send func(any)) bool {
				if rpc["method"] != "session/prompt" {
					return false
				}
				prompts.Add(1)
				switch tc.mode {
				case "disconnect":
					fake.mu.Lock()
					conn := fake.conn
					fake.mu.Unlock()
					_ = conn.Close()
				case "timeout":
				default:
					send(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "acp-session-1", "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "verified output"}}}})
					send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "result": map[string]any{"stopReason": "end_turn"}})
				}
				return true
			}
			if tc.mode == "offline" {
				fake = nil
			}
			var calls atomic.Int32
			h, ctx, a, parent := acpTaskFixture(t, tc.bot, fake, func(req map[string]any) string {
				text := extractAllMessagesText(req)
				if strings.Contains(text, "Background ACP task report") {
					resumes.Add(1)
					if !strings.Contains(text, "original request") || !strings.Contains(text, "sourceMessageId") {
						t.Error("missing context in resumed turn")
					}
					return textCompletion("continued reasoning")
				}
				switch calls.Add(1) {
				case 1:
					return toolCallCompletion("choose", "acp_task", map[string]any{"action": "list"})
				case 2:
					return toolCallCompletion("start", "acp_task", map[string]any{"action": "start", "profileId": "executor", "instruction": "review README.md"})
				}
				return textCompletion("working")
			})
			if tc.mode == "timeout" {
				h.service.acpRunner = func(ctx context.Context, tenant, agent, sid, run, content string) error {
					ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
					defer cancel()
					return h.runACP(ctx, tenant, agent, sid, run, content)
				}
			}
			source, _, err := h.service.Start(ctx, TurnRequest{Tenant: "tenant", Agent: a.ID, Session: parent.ID, MessageID: "origin", Content: "original request", UserID: *parent.CreatedByUserID})
			if err != nil {
				t.Fatal(err)
			}
			task := waitACPTask(t, h, parent.ID, func(task acpTask) bool {
				if task.WakeRun == nil {
					return false
				}
				r, e := h.store.GetRun(ctx, "tenant", a.ID, parent.ID, *task.WakeRun)
				return e == nil && r.Status == "completed"
			})
			if task.SourceRun != source.ID || task.SourceMessage != "origin" || resumes.Load() != 1 {
				t.Fatalf("wrong resume %+v count=%d", task, resumes.Load())
			}
			e := task.executor()
			if e.SameDeviceAsCaller != "same" || e.SameDeviceAsProject != "same" || e.WorkingDir != "/workspace/projects/one" || e.NodeID != "node" || strings.Contains(task.Target, "SECRET") {
				t.Fatal(task.Target)
			}
			if tc.mode == "success" {
				if task.Result != "verified output" || task.Status != "completed" {
					t.Fatalf("%+v", task)
				}
			} else if task.Status != "failed" || task.Error == "" || task.retryable() != (tc.mode == "offline") {
				t.Fatalf("%+v", task)
			}
			h.service.wakeACPTasks(ctx, "")
			if resumes.Load() != 1 || prompts.Load() > 1 {
				t.Fatal("duplicate execution")
			}
		})
	}
}

func TestACPTaskCancellationAndScope(t *testing.T) {
	h, ctx, a, parent := acpTaskFixture(t, true, nil, func(map[string]any) string { return textCompletion("unexpected") })
	run, err := h.store.StartRun(ctx, "tenant", a.ID, parent.ID, "start", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx = context.WithValue(ctx, computerRunKey{}, run.ID)
	call := func(ctx context.Context, call string, args string) (json.RawMessage, error) {
		return h.dispatchAgentTool(ctx, "tenant", a.ID, parent.ID, call, "acp_task", json.RawMessage(args))
	}
	inventory, err := call(ctx, "list", `{"action":"list"}`)
	if err != nil || strings.Contains(string(inventory), "SECRET") || strings.Contains(string(inventory), "denied") || !strings.Contains(string(inventory), "executor") {
		t.Fatalf("%s %v", inventory, err)
	}
	for _, bad := range []string{`{"action":"start","profileId":"denied","instruction":"x"}`, `{"action":"start","profileId":"executor","instruction":"open /Users/some/file"}`, `{"action":"start","profileId":"executor","instruction":"x","files":["secret"]}`} {
		if _, err := call(ctx, "bad", bad); err == nil {
			t.Fatal(bad)
		}
	}
	for _, other := range []context.Context{httpx.WithPrincipal(ctx, httpx.Principal{TenantID: "tenant", UserID: "user-bob"}), httpx.WithPrincipal(ctx, httpx.Principal{TenantID: "tenant", UserID: *parent.CreatedByUserID, APIKey: true}), context.WithValue(ctx, disabledToolsKey{}, map[string]bool{"delegate_agent": true})} {
		if _, err := call(other, "list", `{"action":"list"}`); err == nil {
			t.Fatal("scope bypass")
		}
	}
	h.service.acpRunner = func(ctx context.Context, _, _, _, _, _ string) error { <-ctx.Done(); return ctx.Err() }
	for i := 0; i < 2; i++ {
		if _, err := call(ctx, "once", `{"action":"start","profileId":"executor","instruction":"inspect repo"}`); err != nil {
			t.Fatal(err)
		}
	}
	task := waitACPTask(t, h, parent.ID, func(t acpTask) bool { return true })
	if _, err := call(ctx, "stop", `{"action":"cancel","taskId":"`+task.ID+`"}`); err != nil {
		t.Fatal(err)
	}
	if err := h.store.FinishRun(ctx, "tenant", a.ID, task.ID, task.RunID, "completed", nil, nil); !errors.Is(err, ErrConflict) {
		t.Fatal("accepted late success", err)
	}
	if err := h.store.FinishRun(ctx, "tenant", a.ID, parent.ID, run.ID, "completed", nil, nil); err != nil {
		t.Fatal(err)
	}
	h.service.wakeACPTasks(ctx, "")
	var tasks []acpTask
	if err := h.deps.Gorm.Table("acp_tasks").Find(&tasks).Error; err != nil || len(tasks) != 1 || tasks[0].Status != "cancelled" || tasks[0].WakeRun != nil {
		t.Fatalf("%+v %v", tasks, err)
	}
}
