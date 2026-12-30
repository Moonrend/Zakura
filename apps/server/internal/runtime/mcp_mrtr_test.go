// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// mcpFakeUpstream is a modern (2026-07-28) server whose behavior per request
// is supplied by the test. It records every request.
type mcpFakeUpstream struct {
	*httptest.Server
	mu       sync.Mutex
	requests []mcpTestRequest
	headers  []http.Header
}

func newMCPFakeUpstream(t *testing.T, handle func(n int, req mcpTestRequest, w http.ResponseWriter) any) *mcpFakeUpstream {
	f := &mcpFakeUpstream{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req mcpTestRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.mu.Lock()
		f.requests = append(f.requests, req)
		f.headers = append(f.headers, r.Header.Clone())
		n := len(f.requests)
		f.mu.Unlock()
		result := handle(n, req, w)
		if result == nil {
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *mcpFakeUpstream) snapshot() []mcpTestRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]mcpTestRequest(nil), f.requests...)
}

func mcpClientCaps(req mcpTestRequest) map[string]any {
	meta, _ := req.Params["_meta"].(map[string]any)
	caps, _ := meta[mcpMetaClientCapabilities].(map[string]any)
	return caps
}

type mcpRunFixture struct {
	h                     *handler
	ctx                   context.Context
	agent, session, runID string
}

// newMCPRunFixture is a chat session started by a user, with a running run,
// so MCP input requests have someone to ask.
func newMCPRunFixture(t *testing.T, kind string) mcpRunFixture {
	t.Helper()
	h := mcpTestHandler(t)
	seedTenant(t, h.deps, "tenant")
	seedRuntimeUserSession(t, h.deps, "tenant", "owner", "owner", false)
	ctx := context.Background()
	space, err := h.store.CreateSpace(ctx, "tenant", Space{Name: "S", WorkspaceKind: "local"})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := h.store.CreateAgent(ctx, "tenant", Agent{Name: "A", SpaceID: space.ID})
	if err != nil {
		t.Fatal(err)
	}
	session, err := h.store.CreateSession(ctx, "tenant", "user-tenant-owner", agent.ID, Session{Kind: kind})
	if err != nil {
		t.Fatal(err)
	}
	run, err := h.store.StartRun(ctx, "tenant", agent.ID, session.ID, "go", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	runCtx := context.WithValue(ctx, computerRunKey{}, run.ID)
	runCtx = h.withMCPRunBroker(runCtx, "tenant", agent.ID, session.ID, "call-1")
	return mcpRunFixture{h: h, ctx: runCtx, agent: agent.ID, session: session.ID, runID: run.ID}
}

// waitEvent waits for the first event of a type and returns its payload.
func (f mcpRunFixture) waitEvent(t *testing.T, typ string, after int) map[string]any {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		events, _ := f.h.store.ListEvents(context.Background(), "tenant", f.agent, f.session, 0, 500)
		seen := 0
		for _, e := range events {
			if e.Type == typ {
				if seen == after {
					payload := map[string]any{}
					_ = json.Unmarshal(e.Payload, &payload)
					return payload
				}
				seen++
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no %s event", typ)
	return nil
}

func (f mcpRunFixture) countEvents(typ string) int {
	events, _ := f.h.store.ListEvents(context.Background(), "tenant", f.agent, f.session, 0, 500)
	n := 0
	for _, e := range events {
		if e.Type == typ {
			n++
		}
	}
	return n
}

func TestMCPInputRequiredRoundTripWithFormElicitation(t *testing.T) {
	f := newMCPRunFixture(t, "chat")
	up := newMCPFakeUpstream(t, func(n int, req mcpTestRequest, w http.ResponseWriter) any {
		if n == 1 {
			return map[string]any{"resultType": "input_required", "requestState": "opaque-1", "inputRequests": map[string]any{
				"login": map[string]any{"method": "elicitation/create", "params": map[string]any{"mode": "form", "message": "GitHub username?", "requestedSchema": map[string]any{"type": "object", "properties": map[string]any{"name": map[string]any{"type": "string"}}, "required": []any{"name"}}}},
				"roots": map[string]any{"method": "roots/list", "params": map[string]any{}},
			}}
		}
		return map[string]any{"resultType": "complete", "content": []any{map[string]any{"type": "text", "text": "done"}}}
	})
	type out struct {
		raw json.RawMessage
		err error
	}
	done := make(chan out, 1)
	go func() {
		raw, err := f.h.mcpRPC(f.ctx, mcpTestInstance(up.URL), "tools/call", map[string]any{"name": "whoami", "arguments": map[string]any{"x": 1}})
		done <- out{raw, err}
	}()
	ev := f.waitEvent(t, "elicitation_request", 0)
	if ev["mode"] != "form" || ev["message"] != "GitHub username?" || ev["source"] != "mcp" || ev["toolCallId"] != "call-1" || ev["requestedSchema"] == nil {
		t.Fatalf("elicitation event: %#v", ev)
	}
	id := ev["requestId"].(string)
	if err := f.h.resolveMCPElicitation(context.Background(), "tenant", f.agent, f.session, id, "accept", map[string]any{"name": 42.0}); err == nil {
		t.Fatal("content that violates the schema was accepted")
	}
	if err := f.h.resolveMCPElicitation(context.Background(), "tenant", f.agent, "other-session", id, "accept", map[string]any{"name": "octocat"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("answer from another session: %v", err)
	}
	if err := f.h.resolveMCPElicitation(context.Background(), "tenant", f.agent, f.session, id, "accept", map[string]any{"name": "octocat"}); err != nil {
		t.Fatal(err)
	}
	res := <-done
	if res.err != nil || !strings.Contains(string(res.raw), "done") {
		t.Fatalf("result: %s %v", res.raw, res.err)
	}
	reqs := up.snapshot()
	if len(reqs) != 2 || reqs[0].ID == reqs[1].ID {
		t.Fatalf("retry must be a new request: %#v", reqs)
	}
	retry := reqs[1].Params
	responses, _ := retry["inputResponses"].(map[string]any)
	login, _ := responses["login"].(map[string]any)
	content, _ := login["content"].(map[string]any)
	roots, _ := responses["roots"].(map[string]any)
	if retry["requestState"] != "opaque-1" || retry["name"] != "whoami" || login["action"] != "accept" || content["name"] != "octocat" || roots["roots"] == nil {
		t.Fatalf("retry params: %#v", retry)
	}
	elicitation, _ := mcpClientCaps(reqs[0])["elicitation"].(map[string]any)
	if elicitation["form"] == nil || elicitation["url"] == nil {
		t.Fatalf("interactive run must declare elicitation: %#v", mcpClientCaps(reqs[0]))
	}
	if err := f.h.resolveMCPElicitation(context.Background(), "tenant", f.agent, f.session, id, "accept", map[string]any{"name": "again"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("second answer accepted: %v", err)
	}
}

func TestMCPInputRequiredRoundCap(t *testing.T) {
	up := newMCPFakeUpstream(t, func(n int, req mcpTestRequest, w http.ResponseWriter) any {
		return map[string]any{"resultType": "input_required", "requestState": fmt.Sprintf("s%d", n)}
	})
	_, err := mcpTestHandler(t).mcpRPC(context.Background(), mcpTestInstance(up.URL), "tools/call", map[string]any{"name": "loop"})
	if mcpErrorCode(err) != mcpCodeInputRoundLimit {
		t.Fatalf("round cap: %v", err)
	}
	reqs := up.snapshot()
	if len(reqs) != mcpMaxInputRounds+1 || reqs[len(reqs)-1].Params["requestState"] != fmt.Sprintf("s%d", mcpMaxInputRounds) {
		t.Fatalf("requests: %d", len(reqs))
	}
}

func TestMCPInputRequiredFailsWithoutInteractiveUser(t *testing.T) {
	elicit := map[string]any{"resultType": "input_required", "inputRequests": map[string]any{
		"roots": map[string]any{"method": "roots/list", "params": map[string]any{}},
		"ask":   map[string]any{"method": "elicitation/create", "params": map[string]any{"message": "Approve?", "requestedSchema": map[string]any{"type": "object", "properties": map[string]any{}}}},
	}}
	for name, ctx := range map[string]func(t *testing.T) (context.Context, *handler, mcpRunFixture){
		"no run": func(t *testing.T) (context.Context, *handler, mcpRunFixture) {
			return context.Background(), mcpTestHandler(t), mcpRunFixture{}
		},
		"automation session": func(t *testing.T) (context.Context, *handler, mcpRunFixture) {
			f := newMCPRunFixture(t, "system")
			return f.ctx, f.h, f
		},
	} {
		t.Run(name, func(t *testing.T) {
			runCtx, h, f := ctx(t)
			up := newMCPFakeUpstream(t, func(int, mcpTestRequest, http.ResponseWriter) any { return elicit })
			_, err := h.mcpRPC(runCtx, mcpTestInstance(up.URL), "tools/call", map[string]any{"name": "x"})
			if mcpErrorCode(err) != mcpCodeInputUnavailable {
				t.Fatalf("expected %s, got %v", mcpCodeInputUnavailable, err)
			}
			reqs := up.snapshot()
			if len(reqs) != 1 {
				t.Fatalf("no retry (and no partial answers) expected, got %d requests", len(reqs))
			}
			if _, declared := mcpClientCaps(reqs[0])["elicitation"]; declared {
				t.Fatalf("elicitation declared without a user: %#v", mcpClientCaps(reqs[0]))
			}
			if f.h != nil && f.countEvents("elicitation_request") != 0 {
				t.Fatal("non-interactive run asked the user")
			}
		})
	}
}

func TestMCPInputRequiredDeclinesSampling(t *testing.T) {
	f := newMCPRunFixture(t, "chat")
	up := newMCPFakeUpstream(t, func(int, mcpTestRequest, http.ResponseWriter) any {
		return map[string]any{"resultType": "input_required", "inputRequests": map[string]any{"s": map[string]any{"method": "sampling/createMessage", "params": map[string]any{"messages": []any{}, "maxTokens": 10}}}}
	})
	_, err := f.h.mcpRPC(f.ctx, mcpTestInstance(up.URL), "tools/call", map[string]any{"name": "x"})
	if mcpErrorCode(err) != mcpCodeSamplingUnsupported || len(up.snapshot()) != 1 {
		t.Fatalf("sampling: %v (%d requests)", err, len(up.snapshot()))
	}
}

func TestMCPURLElicitation(t *testing.T) {
	f := newMCPRunFixture(t, "chat")
	step := 0
	var mu sync.Mutex
	up := newMCPFakeUpstream(t, func(n int, req mcpTestRequest, w http.ResponseWriter) any {
		mu.Lock()
		defer mu.Unlock()
		step++
		switch step {
		case 1:
			return map[string]any{"resultType": "input_required", "requestState": "u1", "inputRequests": map[string]any{"key": map[string]any{"method": "elicitation/create", "params": map[string]any{"mode": "url", "message": "Set your API key", "url": "https://mcp.example.com/ui/set_api_key?x=1"}}}}
		case 2:
			// Unsafe URLs are never shown; the client declines them.
			return map[string]any{"resultType": "input_required", "requestState": "u2", "inputRequests": map[string]any{
				"plain": map[string]any{"method": "elicitation/create", "params": map[string]any{"mode": "url", "message": "x", "url": "http://mcp.example.com/a"}},
				"creds": map[string]any{"method": "elicitation/create", "params": map[string]any{"mode": "url", "message": "x", "url": "https://user:pw@mcp.example.com/a"}},
				"js":    map[string]any{"method": "elicitation/create", "params": map[string]any{"mode": "url", "message": "x", "url": "javascript:alert(1)"}},
			}}
		}
		return map[string]any{"resultType": "complete", "content": []any{map[string]any{"type": "text", "text": "ok"}}}
	})
	done := make(chan error, 1)
	go func() {
		_, err := f.h.mcpRPC(f.ctx, mcpTestInstance(up.URL), "tools/call", map[string]any{"name": "connect"})
		done <- err
	}()
	ev := f.waitEvent(t, "elicitation_request", 0)
	if ev["mode"] != "url" || ev["url"] != "https://mcp.example.com/ui/set_api_key?x=1" || ev["urlHost"] != "mcp.example.com" || ev["requestedSchema"] != nil {
		t.Fatalf("url elicitation event: %#v", ev)
	}
	if err := f.h.resolveMCPElicitation(context.Background(), "tenant", f.agent, f.session, ev["requestId"].(string), "accept", map[string]any{"ignored": true}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	reqs := up.snapshot()
	first := reqs[1].Params["inputResponses"].(map[string]any)["key"].(map[string]any)
	if first["action"] != "accept" || first["content"] != nil {
		t.Fatalf("url accept response: %#v", first)
	}
	for key, raw := range reqs[2].Params["inputResponses"].(map[string]any) {
		if raw.(map[string]any)["action"] != "decline" {
			t.Fatalf("%s: unsafe URL not declined: %#v", key, raw)
		}
	}
	if n := f.countEvents("elicitation_request"); n != 1 {
		t.Fatalf("unsafe URLs reached the user: %d events", n)
	}
}

func TestMCPTaskPollingWithInputAndProgress(t *testing.T) {
	f := newMCPRunFixture(t, "chat")
	var updated atomic.Value
	up := newMCPFakeUpstream(t, func(n int, req mcpTestRequest, w http.ResponseWriter) any {
		interval := 5
		switch req.Method {
		case "tools/call":
			ext, _ := mcpClientCaps(req)["extensions"].(map[string]any)
			if ext[mcpTasksExtension] == nil {
				return map[string]any{"resultType": "complete", "content": []any{}}
			}
			return map[string]any{"resultType": "task", "taskId": "t1", "status": "working", "ttlMs": nil, "pollIntervalMs": interval, "createdAt": "", "lastUpdatedAt": ""}
		case "tasks/get":
			if req.Params["taskId"] != "t1" {
				return map[string]any{"resultType": "complete", "taskId": "?", "status": "failed", "error": map[string]any{"code": -1, "message": "wrong task"}}
			}
			if updated.Load() != nil {
				return map[string]any{"resultType": "complete", "taskId": "t1", "status": "completed", "result": map[string]any{"content": []any{map[string]any{"type": "text", "text": "built"}}}}
			}
			if n < 4 {
				return map[string]any{"resultType": "complete", "taskId": "t1", "status": "working", "statusMessage": fmt.Sprintf("step %d", n), "pollIntervalMs": interval}
			}
			return map[string]any{"resultType": "complete", "taskId": "t1", "status": "input_required", "pollIntervalMs": interval, "inputRequests": map[string]any{"ok": map[string]any{"method": "elicitation/create", "params": map[string]any{"message": "Deploy?", "requestedSchema": map[string]any{"type": "object", "properties": map[string]any{"confirm": map[string]any{"type": "boolean"}}}}}}}
		case "tasks/update":
			updated.Store(req.Params["inputResponses"])
			return map[string]any{"resultType": "complete"}
		}
		return map[string]any{}
	})
	done := make(chan error, 1)
	var result json.RawMessage
	go func() {
		var err error
		result, err = f.h.mcpRPC(f.ctx, mcpTestInstance(up.URL), "tools/call", map[string]any{"name": "deploy"})
		done <- err
	}()
	ev := f.waitEvent(t, "elicitation_request", 0)
	if err := f.h.resolveMCPElicitation(context.Background(), "tenant", f.agent, f.session, ev["requestId"].(string), "accept", map[string]any{"confirm": true}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil || !strings.Contains(string(result), "built") {
		t.Fatalf("task result: %s %v", result, err)
	}
	responses, _ := updated.Load().(map[string]any)
	if ok, _ := responses["ok"].(map[string]any); ok["action"] != "accept" {
		t.Fatalf("tasks/update inputResponses: %#v", responses)
	}
	if p := f.waitEvent(t, "tool_call_progress", 0); p["message"] != "step 2" || p["toolCallId"] != "call-1" {
		t.Fatalf("progress event: %#v", p)
	}
}

func TestMCPTaskCancelAndTimeout(t *testing.T) {
	var cancelled atomic.Int32
	up := newMCPFakeUpstream(t, func(n int, req mcpTestRequest, w http.ResponseWriter) any {
		switch req.Method {
		case "tools/call":
			return map[string]any{"resultType": "task", "taskId": "slow", "status": "working", "pollIntervalMs": 20}
		case "tasks/cancel":
			cancelled.Add(1)
			return map[string]any{"resultType": "complete"}
		}
		return map[string]any{"resultType": "complete", "taskId": "slow", "status": "working", "pollIntervalMs": 20}
	})
	h := mcpTestHandler(t)
	before := runtime.NumGoroutine()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := h.mcpRPC(ctx, mcpTestInstance(up.URL), "tools/call", map[string]any{"name": "slow"})
		done <- err
	}()
	time.Sleep(80 * time.Millisecond)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) || cancelled.Load() != 1 {
		t.Fatalf("run cancel: err=%v tasks/cancel=%d", err, cancelled.Load())
	}

	deadline, stop := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer stop()
	if _, err := h.mcpRPC(deadline, mcpTestInstance(up.URL), "tools/call", map[string]any{"name": "slow"}); mcpErrorCode(err) != mcpCodeTaskTimeout || cancelled.Load() != 2 {
		t.Fatalf("tool deadline: err=%v tasks/cancel=%d", err, cancelled.Load())
	}

	// Pollers, timers and task slots are released. (Idle HTTP keep-alive
	// connections are not ours to count.)
	_ = before
	buf := make([]byte, 1<<20)
	stacks := string(buf[:runtime.Stack(buf, true)])
	for _, fn := range []string{"mcpAwaitTask", "mcpAcquireTaskSlot", "mcpResolveResult"} {
		if strings.Contains(stacks, fn) {
			t.Fatalf("goroutine still in %s:\n%s", fn, stacks)
		}
	}
	mcpTaskSlots.Lock()
	slots := len(mcpTaskSlots.m)
	mcpTaskSlots.Unlock()
	if slots != 0 {
		t.Fatalf("task slots not released: %d", slots)
	}
}

func TestMCPTaskPollingConcurrencyIsBoundedPerRun(t *testing.T) {
	var active, peak atomic.Int32
	release := make(chan struct{})
	up := newMCPFakeUpstream(t, func(n int, req mcpTestRequest, w http.ResponseWriter) any {
		if req.Method == "tools/call" {
			return map[string]any{"resultType": "task", "taskId": fmt.Sprint(n), "status": "working", "pollIntervalMs": 1}
		}
		if req.Method == "tasks/get" {
			now := active.Add(1)
			for {
				old := peak.Load()
				if now <= old || peak.CompareAndSwap(old, now) {
					break
				}
			}
			<-release
			active.Add(-1)
			return map[string]any{"resultType": "complete", "taskId": "x", "status": "completed", "result": map[string]any{"content": []any{}}}
		}
		return map[string]any{"resultType": "complete"}
	})
	h := mcpTestHandler(t)
	ctx := context.WithValue(context.Background(), computerRunKey{}, "run-bounded")
	var wg sync.WaitGroup
	for i := 0; i < mcpTaskPollersPerRun*2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = h.mcpRPC(ctx, mcpTestInstance(up.URL), "tools/call", map[string]any{"name": "t"})
		}()
	}
	time.Sleep(300 * time.Millisecond)
	close(release)
	wg.Wait()
	if p := peak.Load(); p < 1 || p > mcpTaskPollersPerRun {
		t.Fatalf("concurrent pollers per run: %d (limit %d)", p, mcpTaskPollersPerRun)
	}
}

func TestMCPRunLogLevelAndLogForwarding(t *testing.T) {
	f := newMCPRunFixture(t, "chat")
	var logLevel atomic.Value
	logLevel.Store("")
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req mcpTestRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		meta, _ := req.Params["_meta"].(map[string]any)
		level, _ := meta[mcpMetaLogLevel].(string)
		logLevel.Store(level)
		id, _ := json.Marshal(req.ID)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/message\",\"params\":{\"level\":\"info\",\"data\":\"chatty\"}}\n\n")
		fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/message\",\"params\":{\"level\":\"error\",\"logger\":\"db\",\"data\":\"connection lost\"}}\n\n")
		fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"content\":[]}}\n\n", id)
	}))
	defer up.Close()
	if _, err := f.h.mcpRPC(f.ctx, mcpTestInstance(up.URL), "tools/call", map[string]any{"name": "x"}); err != nil {
		t.Fatal(err)
	}
	if logLevel.Load() != mcpRunLogLevel {
		t.Fatalf("interactive run log level: %q", logLevel.Load())
	}
	ev := f.waitEvent(t, "run_log", 0)
	data, _ := ev["data"].(map[string]any)
	if ev["message"] != "connection lost" || ev["level"] != "error" || data["source"] != "mcp" || data["logger"] != "db" {
		t.Fatalf("run_log: %#v", ev)
	}
	if f.countEvents("run_log") != 1 {
		t.Fatal("logs below the requested level reached the run log")
	}
	if _, err := mcpTestHandler(t).mcpRPC(context.Background(), mcpTestInstance(up.URL), "tools/call", map[string]any{"name": "x"}); err != nil {
		t.Fatal(err)
	}
	if logLevel.Load() != "" {
		t.Fatalf("log level requested where logs are not surfaced: %q", logLevel.Load())
	}
}

func TestMCPGatewayLogLevelValidation(t *testing.T) {
	h, p := mcpTestGatewayServer(t)
	params := map[string]any{"_meta": map[string]any{mcpMetaLogLevel: "verbose"}}
	rec := mcpGatewayDo(h, p, mcpModernBody(1, "tools/list", params), mcpModernHeaders("tools/list", ""))
	if !strings.Contains(rec.Body.String(), `"code":-32602`) {
		t.Fatalf("invalid log level accepted: %d %s", rec.Code, rec.Body.String())
	}
	params = map[string]any{"_meta": map[string]any{mcpMetaLogLevel: "debug"}}
	rec = mcpGatewayDo(h, p, mcpModernBody(2, "tools/list", params), mcpModernHeaders("tools/list", ""))
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "notifications/message") {
		t.Fatalf("gateway tools/list with log level: %d %s", rec.Code, rec.Body.String())
	}
}

// --- OAuth refresh --------------------------------------------------------

type mcpOAuthFixture struct {
	h        *handler
	inst     mcpInstance
	refreshN atomic.Int32
	forms    chan url.Values
}

func newMCPOAuthFixture(t *testing.T, expiresAt int64, tokenStatus int) (*mcpOAuthFixture, *httptest.Server) {
	t.Helper()
	fx := &mcpOAuthFixture{forms: make(chan url.Values, 16)}
	var currentToken atomic.Value
	currentToken.Store("new-token")
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		fx.refreshN.Add(1)
		fx.forms <- r.PostForm
		if tokenStatus != 200 {
			w.WriteHeader(tokenStatus)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		time.Sleep(20 * time.Millisecond)
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "new-token", "refresh_token": "rotated", "expires_in": 3600, "token_type": "Bearer"})
	}))
	t.Cleanup(tokenSrv.Close)
	mcpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req mcpTestRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if r.Header.Get("Authorization") != "Bearer "+currentToken.Load().(string) {
			w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"content": []any{map[string]any{"type": "text", "text": "authorized"}}}})
	}))
	t.Cleanup(mcpSrv.Close)
	h := mcpTestHandler(t)
	seedTenant(t, h.deps, "tenant")
	id := "oauth-inst"
	secret := map[string]any{"access_token": "old-token", "token": "old-token", "refresh_token": "r1", "oauthTokenEndpoint": tokenSrv.URL + "/token", "oauthClientId": "client-1", "oauthResource": mcpSrv.URL + "/mcp"}
	if expiresAt != 0 {
		secret["expires_at"] = expiresAt
	}
	plain, _ := json.Marshal(secret)
	enc, err := secretBox(h.deps.Secret, "mcp:"+id, plain)
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := json.Marshal(map[string]any{"enc": enc, "hasToken": true})
	config, _ := json.Marshal(map[string]any{"url": mcpSrv.URL + "/mcp"})
	now := h.deps.Clock()
	if _, err := h.deps.DB.Exec(`INSERT INTO component_instances(id,tenant_id,component_type,component_ref,name,config_json,secret_json,status,created_at,updated_at) VALUES(?,?,'mcp','oauth','OAuth',?,?,'ready',?,?)`, id, "tenant", string(config), string(stored), now, now); err != nil {
		t.Fatal(err)
	}
	inst, err := h.getMCPInstance(context.Background(), "tenant", id)
	if err != nil {
		t.Fatal(err)
	}
	fx.h, fx.inst = h, inst
	return fx, mcpSrv
}

func (fx *mcpOAuthFixture) storedSecret(t *testing.T) map[string]any {
	inst, err := fx.h.getMCPInstance(context.Background(), "tenant", fx.inst.ID)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := fx.h.mcpDecryptSecret(inst)
	if err != nil {
		t.Fatal(err)
	}
	return secret
}

func TestMCPUpstreamOAuthRefreshOn401AndRetryOnce(t *testing.T) {
	fx, _ := newMCPOAuthFixture(t, 0, 200)
	// Concurrent calls that all hit 401 share one refresh (tokens rotate).
	var wg sync.WaitGroup
	errs := make(chan error, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			raw, err := fx.h.mcpRPC(context.Background(), fx.inst, "tools/call", map[string]any{"name": "x"})
			if err == nil && !strings.Contains(string(raw), "authorized") {
				err = fmt.Errorf("unexpected result %s", raw)
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if n := fx.refreshN.Load(); n != 1 {
		t.Fatalf("refreshes: %d, want 1", n)
	}
	form := <-fx.forms
	if form.Get("grant_type") != "refresh_token" || form.Get("refresh_token") != "r1" || form.Get("client_id") != "client-1" || !strings.HasSuffix(form.Get("resource"), "/mcp") {
		t.Fatalf("refresh request: %v", form)
	}
	secret := fx.storedSecret(t)
	if secret["access_token"] != "new-token" || secret["refresh_token"] != "rotated" || secret["expires_at"] == nil {
		t.Fatalf("stored tokens: %#v", secret)
	}
}

func TestMCPUpstreamOAuthRefreshesKnownExpiredTokenBeforeCalling(t *testing.T) {
	fx, _ := newMCPOAuthFixture(t, time.Now().Add(-time.Minute).Unix(), 200)
	if _, err := fx.h.mcpRPC(context.Background(), fx.inst, "tools/call", map[string]any{"name": "x"}); err != nil {
		t.Fatal(err)
	}
	if fx.refreshN.Load() != 1 {
		t.Fatalf("refreshes: %d", fx.refreshN.Load())
	}
}

func TestMCPUpstreamOAuthRefreshFailureIsAuthRequired(t *testing.T) {
	fx, _ := newMCPOAuthFixture(t, 0, http.StatusBadRequest)
	_, err := fx.h.mcpRPC(context.Background(), fx.inst, "tools/call", map[string]any{"name": "x"})
	if mcpErrorCode(err) != mcpCodeAuthRequired {
		t.Fatalf("refresh failure: %v", err)
	}
	var lastError *string
	_ = fx.h.deps.DB.QueryRow(`SELECT last_error FROM component_instances WHERE id=?`, fx.inst.ID).Scan(&lastError)
	if lastError == nil || !strings.Contains(*lastError, mcpCodeAuthRequired) {
		t.Fatalf("last_error must offer reconnect: %v", lastError)
	}
	if fx.refreshN.Load() != 1 {
		t.Fatalf("refresh attempts: %d", fx.refreshN.Load())
	}
}

func TestMCPUpstream401WithoutOAuthKeepsOriginalError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	defer srv.Close()
	_, err := mcpTestHandler(t).mcpRPC(context.Background(), mcpTestInstance(srv.URL), "tools/call", map[string]any{"name": "x"})
	var status *mcpHTTPStatusError
	if !errors.As(err, &status) || status.Status != 401 || mcpErrorCode(err) != "" {
		t.Fatalf("API-key 401: %v", err)
	}
}
