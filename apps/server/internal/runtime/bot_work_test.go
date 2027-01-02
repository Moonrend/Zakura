// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

func botWorkHarness(t *testing.T, model http.HandlerFunc) (*handler, context.Context, Session) {
	t.Helper()
	s, a, _ := loopHarness(t, model)
	seedBotUser(t, s.store)
	h := &handler{service: s, store: s.store, deps: s.store.deps}
	p := httpx.Principal{TenantID: "tenant", UserID: "user"}
	ctx := httpx.WithPrincipal(context.Background(), p)
	_, bindings, err := h.zakuraBotRoster(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := h.zakuraBotSession(ctx, p, a.ID, bindings[a.ID])
	if err != nil {
		t.Fatal(err)
	}
	main, err := h.openBotMain(ctx, p, a.ID, bindings[a.ID], "")
	if err != nil || main.ID != legacy {
		t.Fatalf("legacy DM not reused: %+v %v", main, err)
	}
	return h, ctx, main
}

func taskCommand(t *testing.T, h *handler, ctx context.Context, main Session, c botWorkCommand) botWorkTask {
	t.Helper()
	c.SessionID = main.ID
	result, err := h.botWork(ctx, "tenant", main.AgentID, c)
	if err != nil {
		t.Fatal(err)
	}
	return result["task"].(botWorkTask)
}

func awaitWork(t *testing.T, h *handler, ctx context.Context, main Session, status string, count int) botWorkTask {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var tasks []botWorkTask
	for time.Now().Before(deadline) {
		var err error
		tasks, err = h.store.botTasks(ctx, "tenant", main, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(tasks) == 1 && tasks[0].Status == status && tasks[0].Queued == 0 {
			var n int64
			if err = h.deps.Gorm.Table("cloud_agent_events").Where("session_id=? AND type='bot_message' AND payload_json LIKE ?", main.ID, `%"taskId"%`).Count(&n).Error; err != nil {
				t.Fatal(err)
			}
			if n == int64(count) {
				return tasks[0]
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected %s, %d reports, got %+v", status, count, tasks)
	return botWorkTask{}
}

func TestBotWorkConcurrentCommandsAndMainRemainsAvailable(t *testing.T) {
	hold := make(chan struct{})
	defer func() {
		select {
		case <-hold:
		default:
			close(hold)
		}
	}()
	var calls atomic.Int32
	h, ctx, main := botWorkHarness(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), "independent background thread") {
			_, _ = io.WriteString(w, textCompletion("main is free"))
			return
		}
		n := calls.Add(1)
		if n == 1 {
			select {
			case <-hold:
			case <-r.Context().Done():
				return
			}
		}
		if n == 2 && (!strings.Contains(string(body), "first job") || !strings.Contains(string(body), "more detail")) {
			t.Error("followup lost its thread")
		}
		_, _ = io.WriteString(w, textCompletion(fmt.Sprintf("worker reply %d", n)))
	})
	c := botWorkCommand{SessionID: main.ID, Action: "start", RequestID: "start-id", Content: "first job"}
	var wg sync.WaitGroup
	ids := make(chan string, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := h.botWork(ctx, "tenant", main.AgentID, c)
			if err != nil {
				t.Error(err)
				return
			}
			ids <- out["task"].(botWorkTask).ID
		}()
	}
	wg.Wait()
	close(ids)
	task := <-ids
	if task == "" {
		t.Fatal("worker missing")
	}
	for id := range ids {
		if id != task {
			t.Fatal("duplicate worker")
		}
	}
	c.Content = "conflict"
	if _, err := h.botWork(ctx, "tenant", main.AgentID, c); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed retry: %v", err)
	}
	run, _, err := h.service.StartTurn(ctx, "tenant", main.AgentID, main.ID, "meanwhile", nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	waitForAgentRun(t, h.store, main.AgentID, main.ID, run.ID)
	follow := botWorkCommand{Action: "followup", RequestID: "next", TaskID: task, Content: "more detail"}
	if got := taskCommand(t, h, ctx, main, follow); got.Queued != 1 || got.Status != "running" {
		t.Fatalf("queued followup: %+v", got)
	}
	close(hold)
	final := awaitWork(t, h, ctx, main, "completed", 2)
	if final.Result != "worker reply 2" || calls.Load() != 2 {
		t.Fatalf("final: %+v, calls %d", final, calls.Load())
	}
	taskCommand(t, h, ctx, main, follow)
	follow.RequestID = "reopen"
	follow.Content = "continue after completion"
	if next := taskCommand(t, h, ctx, main, follow); next.ID != task {
		t.Fatalf("reopened as another task: %+v", next)
	}
	final = awaitWork(t, h, ctx, main, "completed", 3)
	if final.Result != "worker reply 3" || calls.Load() != 3 {
		t.Fatalf("replay or stale result: %+v", final)
	}
	var frames int64
	h.deps.Gorm.Table("zakurabot_messages").Where("id LIKE 'work:%'").Count(&frames)
	if frames != 3 {
		t.Fatalf("delivery count: %d", frames)
	}
}

func TestBotWorkCancelClearsQueueAndCannotRetarget(t *testing.T) {
	hold := make(chan struct{})
	defer close(hold)
	h, ctx, main := botWorkHarness(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-hold:
		case <-r.Context().Done():
		}
	})
	task := taskCommand(t, h, ctx, main, botWorkCommand{Action: "start", RequestID: "first", Content: "long job"})
	taskCommand(t, h, ctx, main, botWorkCommand{TaskID: task.ID, Action: "followup", RequestID: "next", Content: "queued"})
	cancel := botWorkCommand{TaskID: task.ID, Action: "cancel", RequestID: "cancel"}
	taskCommand(t, h, ctx, main, cancel)
	awaitWork(t, h, ctx, main, "cancelled", 1)
	taskCommand(t, h, ctx, main, botWorkCommand{TaskID: task.ID, Action: "followup", RequestID: "fresh", Content: "retry"})
	if got := taskCommand(t, h, ctx, main, cancel); got.Status != "running" || got.RunID == task.RunID {
		t.Fatalf("stale cancel: %+v", got)
	}
	cancel.RequestID = "second-stop"
	taskCommand(t, h, ctx, main, cancel)
	awaitWork(t, h, ctx, main, "cancelled", 2)
}

func TestBotWorkRecoveryUsesQueueAndReportsInterruptedOnce(t *testing.T) {
	var calls atomic.Int32
	h, ctx, main := botWorkHarness(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, textCompletion("recovered followup"))
	})
	o := sessionBotOrigin(main)
	o.Platform = "bot-work"
	o.ParentSession = main.ID
	o.ParentAgent = main.AgentID
	o.BindingID = ""
	task := Session{ID: "worker", AgentID: main.AgentID, Kind: "bot-work", Title: "Job", Status: "active", Origin: raw(o), CreatedAt: h.store.now()}
	if err := h.admitWork(ctx, "tenant", main, task, botWorkCommand{Action: "start", RequestID: "one", Content: "no replay"}); err != nil {
		t.Fatal(err)
	}
	queued, err := h.store.PendingQueue(ctx, "tenant", main.AgentID, task.ID)
	if err != nil || len(queued) != 1 {
		t.Fatalf("queue: %+v %v", queued, err)
	}
	run, err := h.store.StartRunWith(ctx, "tenant", main.AgentID, task.ID, runStartSpec{MessageID: queued[0].ID, Content: queued[0].Content, fromBotQueue: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = h.admitWork(ctx, "tenant", main, task, botWorkCommand{TaskID: task.ID, Action: "followup", RequestID: "two", Content: "recover this"}); err != nil {
		t.Fatal(err)
	}
	if n, err := h.store.RecoverRuns(ctx); err != nil || n != 1 {
		t.Fatalf("recover %d: %v", n, err)
	}
	if n, err := h.store.RecoverRuns(ctx); err != nil || n != 0 {
		t.Fatalf("second recover %d: %v", n, err)
	}
	if err = h.store.FinishRun(ctx, "tenant", main.AgentID, task.ID, run.ID, "completed", nil, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("late worker completion: %v", err)
	}
	restarted := NewService(h.store)
	restarted.recoverBotQueues(context.Background())
	restarted.recoverBotQueues(context.Background())
	final := awaitWork(t, h, ctx, main, "completed", 2)
	if final.Result != "recovered followup" || calls.Load() != 1 {
		t.Fatalf("replayed worker: %+v (%d)", final, calls.Load())
	}
	var failed int64
	h.deps.Gorm.Table("cloud_agent_events").Where("session_id=? AND type='bot_message' AND payload_json LIKE ?", main.ID, `%"status":"failed"%`).Count(&failed)
	if failed != 1 {
		t.Fatalf("failure reports: %d", failed)
	}
}

func TestBotWorkProjectAndToolScope(t *testing.T) {
	h, ctx, main := botWorkHarness(t, func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, textCompletion("only alpha")) })
	p, _ := httpx.PrincipalFrom(ctx)
	o := sessionBotOrigin(main)
	if err := h.deps.Gorm.Exec(`INSERT INTO space_projects(id,tenant_id,space_id,slug,name,created_at,updated_at) VALUES('one','tenant',?,'alpha','Alpha','now','now')`, o.SpaceID).Error; err != nil {
		t.Fatal(err)
	}
	project, err := h.openBotMain(ctx, p, main.AgentID, o.BindingID, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	again, err := h.openBotMain(ctx, p, main.AgentID, o.BindingID, "alpha")
	if err != nil || again.ID != project.ID || project.ID == main.ID {
		t.Fatalf("unstable project main %v %v", again, err)
	}
	if _, err = h.openBotMain(ctx, p, main.AgentID, o.BindingID, "../alpha"); err == nil {
		t.Fatal("invalid slug")
	}
	task := taskCommand(t, h, ctx, project, botWorkCommand{Action: "start", RequestID: "one", Content: "do alpha"})
	awaitWork(t, h, ctx, project, "completed", 1)
	if task.Project == nil || *task.Project != "alpha" {
		t.Fatalf("project missing: %+v", task)
	}
	var count int64
	h.deps.Gorm.Table("zakurabot_messages").Count(&count)
	if count != 0 {
		t.Fatal("project leaked into global DM")
	}
	c := botWorkCommand{SessionID: main.ID, TaskID: task.ID, Action: "followup", Content: "do beta", RequestID: "two"}
	if _, err = h.botWork(ctx, "tenant", main.AgentID, c); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-project follow-up: %v", err)
	}
	for _, name := range []string{"delegate_agent", "tool_search", "tool_execute", "shell_exec", "codemode", "mcp__notes__find"} {
		if _, err = h.botToolContext(ctx, "tenant", main.AgentID, project.ID, name, json.RawMessage(`{}`)); err != nil {
			t.Errorf("project blocked Agent tool %s: %v", name, err)
		}
	}
	for _, name := range []string{"chat_dm", "chat_group_send", "chat_read_file", "chat_react"} {
		if _, err = h.dispatchAgentTool(ctx, "tenant", main.AgentID, project.ID, "call", name, json.RawMessage(`{}`)); !errors.Is(err, ErrNotFound) {
			t.Errorf("project access to global DM tool %s: %v", name, err)
		}
	}
	if _, _, err = h.service.StartTurn(ctx, "tenant", main.AgentID, task.ID, "fake", nil, nil, false); err == nil {
		t.Fatal("user entered worker directly")
	}
	if _, err = h.store.UpdateSession(ctx, "tenant", main.AgentID, project.ID, map[string]any{"project": "beta"}); err == nil {
		t.Fatal("changed project in place")
	}
	for _, actor := range []httpx.Principal{{TenantID: "tenant", UserID: "other"}, {TenantID: "another", UserID: "user"}, {TenantID: "tenant", APIKey: true, UserID: "user"}} {
		if _, err = h.store.GetSession(httpx.WithPrincipal(ctx, actor), actor.TenantID, main.AgentID, task.ID); err == nil {
			t.Fatal("worker readable outside scope")
		}
	}
	if err = h.deps.Gorm.Exec("UPDATE space_projects SET id='replacement' WHERE id='one'").Error; err != nil {
		t.Fatal(err)
	}
	if _, err = h.botWork(ctx, "tenant", main.AgentID, botWorkCommand{Action: "list", SessionID: project.ID}); err == nil {
		t.Fatal("reused slug inherited prior scope")
	}
}

func TestBotWorkHTTPRoundTrip(t *testing.T) {
	d := testDeps(t)
	token := seedProviderAdmin(t, d, "tenant")
	store := NewStore(d)
	ctx := context.Background()
	space, err := store.CreateSpace(ctx, "tenant", Space{Name: "Space"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := store.CreateAgent(ctx, "tenant", Agent{Name: "Bot", SpaceID: space.ID})
	if err != nil {
		t.Fatal(err)
	}
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, textCompletion("roundtrip result"))
	}))
	defer model.Close()
	up, err := store.CreateUpstream(ctx, "tenant", Upstream{Name: "model", Protocol: "openai", Config: raw(map[string]any{"baseUrl": model.URL})})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.CreateRoute(ctx, "tenant", ModelRoute{Name: "default", Capability: "chat", UpstreamID: up.ID, Model: "mock", Priority: 100, Weight: 100, IsDefault: true})
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	RegisterRoutes(router, d)
	server := httptest.NewServer(router)
	defer server.Close()
	request := func(method, path string, body any, expected int) map[string]any {
		t.Helper()
		code, out := doJSON(t, server.Client(), method, server.URL+"/api/"+path, token, body)
		if code != expected {
			t.Fatalf("%s %s returned %d: %v", method, path, code, out)
		}
		return out
	}
	main := request("POST", "zakurabot/sessions/"+a.ID, map[string]string{"action": "start"}, 200)["session"].(map[string]any)["sessionId"].(string)
	path := "zakurabot/agents/" + a.ID + "/work"
	job := request("POST", path, map[string]string{"sessionId": main, "action": "start", "content": "test job", "requestId": "r1"}, 200)["task"].(map[string]any)
	waitForAgentRun(t, store, a.ID, job["id"].(string), job["runId"].(string))
	list := request("GET", path+"?sessionId="+main, nil, 200)["tasks"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["result"] != "roundtrip result" {
		t.Fatalf("tasks: %v", list)
	}
	history := request("GET", "agents/"+a.ID+"/cloud/sessions/"+main, nil, 200)
	events, _ := json.Marshal(history["events"])
	if !strings.Contains(string(events), `"taskId":"`+job["id"].(string)+`"`) {
		t.Fatalf("missing result trace: %s", events)
	}
	request("POST", "agents/"+a.ID+"/cloud/sessions", map[string]any{"origin": map[string]any{"botMode": true, "platform": "bot-work"}}, 400)
}

func TestBotMainModelDispatchAndNoDuplicateFinal(t *testing.T) {
	var mainCalls atomic.Int32
	h, store, space, p, _ := newInMemoryGroupHarness(t, func(body map[string]any) string {
		system := extractPromptSystem(body)
		tools := strings.Join(requestToolNames(body), ",")
		if strings.Contains(system, "independent background thread") {
			if strings.Contains(tools, "bot_work") || strings.Contains(tools, "chat_reply") || strings.Contains(tools, "delegate_agent") {
				t.Errorf("worker can relay: %s", tools)
			}
			return textCompletion("background result")
		}
		switch mainCalls.Add(1) {
		case 1:
			if !strings.Contains(tools, "bot_work") {
				t.Errorf("main missing bot_work: %s", tools)
			}
			return toolCallCompletion("start-1", "bot_work", map[string]string{"action": "start", "content": "background test"})
		case 2:
			return toolCallCompletion("reply-1", "chat_reply", map[string]string{"text": "started"})
		case 3:
			return textCompletion("internal only")
		default:
			if !strings.Contains(string(raw(body["messages"])), "background result") {
				t.Error("next main turn missed its background report")
			}
			return textCompletion("plain-text response")
		}
	})
	h.service.postRun = false
	ctx := httpx.WithPrincipal(context.Background(), p)
	a, err := store.CreateAgent(ctx, "tenant", Agent{SpaceID: space.ID, Name: "Personal"})
	if err != nil {
		t.Fatal(err)
	}
	_, bindings, err := h.zakuraBotRoster(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	main, err := h.openBotMain(ctx, p, a.ID, bindings[a.ID], "")
	if err != nil {
		t.Fatal(err)
	}
	first, _, err := h.service.StartTurn(ctx, "tenant", a.ID, main.ID, "start work", nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	waitForAgentRun(t, store, a.ID, main.ID, first.ID)
	task := awaitWork(t, h, ctx, main, "completed", 1)
	if task.Result != "background result" {
		t.Errorf("bad result: %v", task)
	}
	second, _, err := h.service.StartTurn(ctx, "tenant", a.ID, main.ID, "next", nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	waitForAgentRun(t, store, a.ID, main.ID, second.ID)
	var bubbles []string
	if err = h.deps.Gorm.Table("cloud_agent_events").Where("session_id=? AND type='bot_message'", main.ID).Pluck("payload_json", &bubbles).Error; err != nil {
		t.Fatal(err)
	}
	all := strings.Join(bubbles, "\n")
	if len(bubbles) != 3 || !strings.Contains(all, "plain-text response") || strings.Contains(all, "internal only") || !strings.Contains(all, `"sourceRunId":"`+first.ID+`"`) {
		t.Fatalf("unexpected delivery: %s", all)
	}
}
