// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

func acpV1Frames(t *testing.T) [][]byte {
	t.Helper()
	data, err := os.ReadFile("testdata/acp-v1-compatibility.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	rows := bytes.Split(bytes.TrimSpace(data), []byte("\n"))
	if len(rows) != 17 {
		t.Fatal(len(rows))
	}
	for _, line := range rows {
		if !json.Valid(line) {
			t.Fatalf("invalid fixture %s", line)
		}
	}
	return rows
}

func TestACPV1Updates(t *testing.T) {
	rows := acpV1Frames(t)
	rt, events := acpUpdateRig(t, &fakeACPAdapter{})
	for i, row := range rows[:11] {
		if i == 7 {
			rt.mu.Lock()
			rt.currentRunID = ""
			rt.mu.Unlock()
		}
		rt.handleLine(row)
		if i == 9 && rt.snapshot()["models"].(map[string]any)["currentId"] != "a" {
			t.Fatal("missing model")
		}
	}
	all := events()
	children := eventsOfType(all, "acp_subagent")
	messages := eventsOfType(all, "acp_session_message")
	if len(children) != 2 || children[0]["state"].(map[string]any)["status"] != "running" || children[1]["state"].(map[string]any)["stopReason"] != "end_turn" {
		t.Fatal(children)
	}
	if len(messages) != 2 || messages[1]["viewSessionId"] != "worker" || messages[1]["text"] != " world" {
		t.Fatal(messages)
	}
	for typ, text := range map[string]string{"acp_subagent_update": "# Child plan", "acp_plan": "# Review", "tool_call_result": "worker", "assistant_delta": "Worker finished", "run_log": "Background task finished"} {
		found := 0
		for _, e := range all {
			if e.Type == typ && strings.Contains(string(e.Payload), text) {
				found++
				if (typ == "run_log" || typ == "assistant_delta") && (e.RunID != nil || !strings.Contains(string(e.Payload), `"acpBackground":true`)) {
					t.Fatal(string(e.Payload))
				}
			}
		}
		if found != 1 {
			t.Errorf("%s count %d", typ, found)
		}
	}
	models, _ := rt.snapshot()["models"].(map[string]any)
	if models["currentId"] != nil {
		t.Fatal(models)
	}
	rt.mu.Lock()
	rt.authStatusSupported = true
	rt.state["authStatus"] = map[string]any{"state": "authenticated", "accounts": []any{map[string]any{"label": "old"}}}
	rt.mu.Unlock()
	rt.handleLine(rows[16])
	status := rt.snapshot()["authStatus"].(map[string]any)
	if status["state"] != "unauthenticated" || strings.Contains(string(rawJSON(status)), "old") {
		t.Fatal(status)
	}
}

func acpV1Reply(t *testing.T, replies <-chan map[string]any) map[string]any {
	t.Helper()
	select {
	case rpc := <-replies:
		return rpc
	case <-time.After(3 * time.Second):
		t.Fatal("no reply")
		return nil
	}
}

func TestACPV1RequestOwnership(t *testing.T) {
	rows := acpV1Frames(t)
	for _, order := range [][]int{{11, 12}, {12, 11}} {
		t.Run(fmt.Sprint(order), func(t *testing.T) {
			replies := make(chan map[string]any, 8)
			rt, events := acpUpdateRig(t, &fakeACPAdapter{onRPC: func(_ string, rpc map[string]any, _ func(any)) bool {
				if rpc["method"] == nil {
					replies <- rpc
					return true
				}
				return false
			}})
			rt.handleLine(rows[0])
			for _, i := range order {
				rt.handleLine(rows[i])
			}
			for until := time.Now().Add(3 * time.Second); len(eventsOfType(events(), "elicitation_request")) < 2; time.Sleep(time.Millisecond) {
				if time.Now().After(until) {
					t.Fatal("requests not independently persisted")
				}
			}
			rt.handleLine(rows[13])
			rt.handleLine(rows[13])
			reply := acpV1Reply(t, replies)
			if reply["id"] != float64(7) || reply["result"].(map[string]any)["action"] != "cancel" {
				t.Fatal(reply)
			}
			rt.mu.Lock()
			rt.leases = 1
			rt.mu.Unlock()
			if !rt.cancelTurn(nil) {
				t.Fatal("cancel failed")
			}
			rt.mu.Lock()
			child := rt.inbound["7"]
			rt.leases = 0
			rt.mu.Unlock()
			if child.interaction == "" || child.interaction == "7" || child.child != "worker" || child.run != "" {
				t.Fatal(child)
			}
			body := map[string]any{"requestId": child.interaction, "action": "accept", "content": map[string]any{"sections": []any{}}}
			if rt.resolveDecision(body, false) == nil {
				t.Fatal("minItems ignored")
			}
			body["content"] = map[string]any{"sections": []any{"details"}}
			if err := rt.resolveDecision(body, false); err != nil {
				t.Fatal(err)
			}
			if rt.resolveDecision(body, false) == nil {
				t.Fatal("accepted duplicate answer")
			}
			reply = acpV1Reply(t, replies)
			if reply["id"] != "7" || !strings.Contains(string(rawJSON(reply)), `"sections":["details"]`) {
				t.Fatal(reply)
			}
			rt.handleLine(bytes.Replace(rows[11], []byte(`"id":7`), []byte(`"id":9007199254740993`), 1))
			rt.handleLine(bytes.Replace(rows[13], []byte(`:7`), []byte(`:9007199254740993`), 1))
			reply = acpV1Reply(t, replies)
			result, _ := reply["result"].(map[string]any)
			if result["action"] != "cancel" {
				t.Fatal(reply)
			}
			select {
			case extra := <-replies:
				t.Fatalf("duplicate answer %v", extra)
			default:
			}
		})
	}
}

func TestACPV1LoginScope(t *testing.T) {
	rows := acpV1Frames(t)
	for _, action := range []string{"accept", "decline", "mismatch"} {
		t.Run(action, func(t *testing.T) {
			var link, complete map[string]any
			_ = json.Unmarshal(rows[14], &link)
			_ = json.Unmarshal(rows[15], &complete)
			var authID any
			fake := &fakeACPAdapter{requireAuth: true}
			fake.onRPC = func(_ string, rpc map[string]any, send func(any)) bool {
				switch rpc["method"] {
				case "initialize":
					send(acpInitializeReply(rpc, map[string]any{"protocolVersion": 1, "authMethods": []any{map[string]any{"id": "other-sso", "name": "Example SSO"}}}))
				case "authenticate":
					authID = rpc["id"]
					if action != "mismatch" {
						link["params"].(map[string]any)["requestId"] = authID
					}
					send(link)
				case nil:
					if rpc["id"] != "approval" {
						return false
					}
					want := action
					if action == "mismatch" {
						want = "cancel"
					}
					if rpc["result"].(map[string]any)["action"] != want {
						t.Errorf("unexpected login result %v", rpc)
					}
					send(complete)
					send(complete)
					fake.authenticated = action == "accept"
					if fake.authenticated {
						send(map[string]any{"jsonrpc": "2.0", "id": authID, "result": map[string]any{}})
					} else {
						send(map[string]any{"jsonrpc": "2.0", "id": authID, "error": map[string]any{"code": -32000, "message": "authentication required"}})
					}
				default:
					return false
				}
				return true
			}
			rig := newLoginSessionRig(t, fake)
			v := rig.login(t, "start", "other-sso")
			if action == "mismatch" {
				if v.ChallengeID != "" || v.VerificationURI != "" {
					t.Fatal("unrelated challenge exposed")
				}
			} else {
				if v.ChallengeID == "" || v.VerificationURI != "https://id.example.test/authorize?challenge=sample" {
					t.Fatal(v)
				}
				rig.post(t, "login/open", string(rawJSON(map[string]string{"attemptId": v.AttemptID, "challengeId": v.ChallengeID, "action": action})), http.StatusNoContent)
			}
			if done := rig.settled(t, v); (done.Status == "success") != (action == "accept") {
				t.Fatal(done)
			}
		})
	}
}

func TestACPV1TerminalScope(t *testing.T) {
	rt, events := acpUpdateRig(t, &fakeACPAdapter{})
	rt.handleLine(acpV1Frames(t)[0])
	ctx := context.Background()
	if got, err := rt.sessionPath("worker", ""); err != nil || got != "/workspace/src" {
		t.Fatal(got, err)
	}
	if _, err := rt.sessionPath("worker", "/workspace/elsewhere"); err == nil {
		t.Fatal("escaped child directory")
	}
	rt.mu.Lock()
	rt.terminals["term-1"] = &acpTerminal{id: "term-1", output: "audit-output", done: make(chan struct{}), closeMethod: "host.pty.close"}
	rt.mu.Unlock()
	acpUpdate(rt, map[string]any{"sessionUpdate": "tool_call", "toolCallId": "termcall", "title": "test", "status": "in_progress", "content": []any{map[string]any{"type": "terminal", "terminalId": "term-1"}}})
	params := map[string]any{"terminalId": "term-1", "sessionId": "acp-session-1"}
	if _, err := rt.terminalCallback(ctx, "terminal/release", params); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.terminalCallback(ctx, "terminal/output", params); err == nil {
		t.Fatal("released terminal is reachable")
	}
	acpUpdate(rt, map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "termcall", "status": "completed"})
	if got := eventsOfType(events(), "tool_call_result"); len(got) != 1 || got[0]["resultText"] != "audit-output" {
		t.Fatal(got)
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if len(rt.releasedOutput) != 0 {
		t.Fatal("unbounded terminal retention")
	}
}

func TestACPV1LiveChildRequestDuringLoad(t *testing.T) {
	replies := make(chan map[string]any, 4)
	rt, events := acpUpdateRig(t, &fakeACPAdapter{onRPC: func(_ string, rpc map[string]any, _ func(any)) bool {
		if rpc["method"] != nil {
			return false
		}
		replies <- rpc
		return true
	}})
	rt.mu.Lock()
	rt.currentRunID, rt.acpSessionID = "", ""
	rt.workingDir, rt.additionalDirectories = "/workspace/projects/main", []string{"/workspace/projects/other"}
	rt.loadingID, rt.loadRPC, rt.replaying = "root", "load", true
	rt.pending["load"] = make(chan acpRPCReply, 1)
	rt.mu.Unlock()
	rt.handleLine([]byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"root","update":{"sessionUpdate":"subagent_update","sessionId":"worker","cwd":"/workspace/private","state":{"state":"running"},"capabilities":{"cancel":{}}}}}`))
	rt.handleLine([]byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"worker","update":{"sessionUpdate":"subagent_update","sessionId":"nested"}}}`))
	rt.handleLine([]byte(`{"jsonrpc":"2.0","method":"elicitation/create","id":6,"params":{"sessionId":"nested","mode":"form","message":"Ready?","requestedSchema":{"type":"object","properties":{}}}}`))
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(time.Millisecond) {
		requests := eventsOfType(events(), "elicitation_request")
		if len(requests) == 1 {
			if requests[0]["childSessionId"] != "nested" {
				t.Fatal(requests)
			}
			if err := rt.resolveDecision(map[string]any{"requestId": requests[0]["requestId"], "action": "decline"}, false); err != nil {
				t.Fatal(err)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("live request blocked by replay")
		}
	}
	if reply := acpV1Reply(t, replies); reply["result"].(map[string]any)["action"] != "decline" {
		t.Fatal(reply)
	}
	rt.handleLine([]byte(`{"jsonrpc":"2.0","id":"load","result":{}}`))
	if dir, err := rt.sessionPath("nested", ""); err != nil || dir != "/workspace/projects/main" {
		t.Fatal(dir, err)
	}
	if _, err := rt.sessionPath("nested", "/workspace/private/file"); err == nil {
		t.Fatal("historical directory authorized")
	}
	if rt.subagents["worker"].active() || rt.subagents["worker"].cancel {
		t.Fatal("historical activity or capability retained")
	}
	patch := func(dirs any) {
		rt.handleUpdate(map[string]any{"sessionId": "root", "update": map[string]any{"sessionUpdate": "subagent_update", "sessionId": "worker", "cwd": "/workspace/projects/main/src", "additionalDirectories": dirs}})
	}
	patch([]any{})
	if _, err := rt.sessionPath("nested", "/workspace/projects/other/file"); err == nil {
		t.Fatal("empty list inherited additional roots")
	}
	patch(nil)
	if _, err := rt.sessionPath("nested", "/workspace/projects/other/file"); err != nil {
		t.Fatal(err)
	}
	if dir, err := rt.sessionPath("nested", ""); err != nil || dir != "/workspace/projects/main/src" {
		t.Fatal(dir, err)
	}
}

func TestACPV1Negotiation(t *testing.T) {
	for _, feature := range []string{"minimal", "list", "delete", "additionalDirectories", "options", "all"} {
		t.Run(feature, func(t *testing.T) {
			enabled := func(k string) bool { return feature == k || feature == "all" }
			caps := map[string]any{}
			for _, k := range []string{"list", "delete", "additionalDirectories", "options"} {
				if enabled(k) {
					caps[k] = map[string]any{}
				}
			}
			mcp := map[string]any{}
			if feature != "minimal" {
				mcp["http"] = feature == "all"
			}
			fake := &fakeACPAdapter{onRPC: func(_ string, rpc map[string]any, send func(any)) bool {
				switch rpc["method"] {
				case "initialize":
					send(acpInitializeReply(rpc, map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"sessionCapabilities": caps, "mcpCapabilities": mcp}}))
				case "session/options":
					send(acpInitializeReply(rpc, map[string]any{"configOptions": []any{map[string]any{"id": "fast", "category": "speed", "type": "boolean", "name": "Speed", "currentValue": false}, map[string]any{"id": "engine", "category": "model", "type": "select", "name": "Engine", "currentValue": "a", "options": []any{map[string]any{"value": "a", "name": "A"}}}}}))
				case "session/new":
					params := rpc["params"].(map[string]any)
					entries, ok := params["configOptions"].([]any)
					if ok != enabled("options") || ok && (len(entries) != 2 || entries[0].(map[string]any)["type"] != "boolean" || entries[1].(map[string]any)["configId"] != "engine") {
						t.Errorf("initial options %v", entries)
					}
					return false
				default:
					return false
				}
				return true
			}}
			m, a, s := acpAuthHarness(t, fake)
			s.Origin = rawJSON(map[string]any{"acpInitialOptions": map[string]any{"model": "a", "speed": true}})
			rt, err := m.start(context.Background(), "tenant", a.ID, s.ID, "codex", "", s, map[string]any{"command": "fake-adapter", "forceHttpMcp": true})
			if err != nil {
				t.Fatal(err)
			}
			defer rt.close(nil)
			if rt.listSupported != enabled("list") || rt.deleteSupported != enabled("delete") || rt.directoriesSupported != enabled("additionalDirectories") || fake.has("session/options") != enabled("options") || rt.mcpHTTP != (feature == "all") {
				t.Fatal("capability mismatch")
			}
		})
	}
}

func TestACPV1AuthoritativeOptions(t *testing.T) {
	options := []any{
		map[string]any{"id": "engine", "name": "Engine", "category": "model", "type": "select", "currentValue": "b", "options": []any{map[string]any{"value": "a", "name": "A"}, map[string]any{"value": "b", "name": "B"}}},
		map[string]any{"id": "fast", "name": "Fast", "category": "speed", "type": "boolean", "currentValue": false},
	}
	fake := &fakeACPAdapter{onRPC: func(_ string, rpc map[string]any, send func(any)) bool {
		params, _ := rpc["params"].(map[string]any)
		switch rpc["method"] {
		case "initialize":
			send(acpInitializeReply(rpc, map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"sessionCapabilities": map[string]any{"options": map[string]any{}}}}))
		case "session/options":
			send(acpInitializeReply(rpc, map[string]any{"configOptions": options}))
		case "session/new":
			if got := string(rawJSON(params["configOptions"])); got != `[{"configId":"engine","value":"a"},{"configId":"fast","type":"boolean","value":true}]` {
				t.Error(got)
			}
			send(acpInitializeReply(rpc, map[string]any{"sessionId": "custom", "configOptions": options}))
		case "session/set_config_option":
			if params["configId"] != "fast" || params["value"] != true || params["type"] != "boolean" {
				t.Error(params)
			}
			send(acpInitializeReply(rpc, map[string]any{"configOptions": options}))
		default:
			return false
		}
		return true
	}}
	m, a, s := acpAuthHarness(t, fake)
	model := "a"
	s.Model = &model
	s.Origin = rawJSON(map[string]any{"acpInitialOptions": map[string]any{"speed": true}})
	ctx := context.Background()
	rt, err := m.start(ctx, "tenant", a.ID, s.ID, "codex", "", s, map[string]any{"command": "adapter"})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.close(nil)
	if fake.has("session/set_model") || fake.has("session/set_config_option") {
		t.Fatal("reapplied model after agent ignored initial value")
	}
	for id, value := range map[string]any{"engine": "missing", "fast": "true", "deleted": true} {
		if rt.patch(ctx, map[string]any{"configId": id, "value": value}) == nil || fake.has("session/set_config_option") {
			t.Fatal("invalid setting sent", id)
		}
	}
	if err := rt.patch(ctx, map[string]any{"configId": "fast", "value": true}); err != nil {
		t.Fatal(err)
	}
	state := rt.snapshot()
	if state["models"].(map[string]any)["currentId"] != "b" || state["speed"].(map[string]any)["current"] != false || state["config"].(map[string]any)["fast"] != false {
		t.Fatal(state)
	}
}

func TestACPV1CustomConfig(t *testing.T) {
	selectOption := func(id, category string) any {
		return map[string]any{"id": id, "name": id, "category": category, "type": "select", "currentValue": "a", "options": []any{map[string]any{"group": "g", "name": "Group", "options": []any{map[string]any{"name": "A", "value": "a"}, map[string]any{"name": "B", "value": "b"}}}}}
	}
	custom := selectOption("layout", "_presentation")
	if parsed := parseACPConfigOptions([]any{custom}); parsed.models != nil || parsed.reasoning != nil {
		t.Fatal(parsed)
	}
	rt, _ := acpUpdateRig(t, &fakeACPAdapter{})
	acpUpdate(rt, map[string]any{"sessionUpdate": "config_option_update", "configOptions": []any{custom, selectOption("one", "model"), selectOption("two", "model"), selectOption("policy", "mode"), selectOption("other", "mode")}})
	if err := rt.patch(context.Background(), map[string]any{"configId": "layout", "value": "b"}); err != nil {
		t.Fatal(err)
	}
	s := rt.snapshot()
	if s["models"].(map[string]any)["configId"] != "one" || s["modes"].(map[string]any)["configId"] != "policy" || s["configOptions"].([]any)[0].(map[string]any)["currentValue"] != "b" {
		t.Fatal(s)
	}
}

func TestACPV1ChildCancellation(t *testing.T) {
	cancelled := make(chan map[string]any, 2)
	fake := &fakeACPAdapter{onRPC: func(_ string, rpc map[string]any, _ func(any)) bool {
		if rpc["method"] != "session/cancel" {
			return false
		}
		cancelled <- rpc
		return true
	}}
	rig := newLoginSessionRig(t, fake)
	rt, err := rig.h.acp.ensure(context.Background(), "tenant", rig.key.agent, rig.key.sid)
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	rig.h.registerACP(router)
	post := func(runtime string, status int) {
		t.Helper()
		req := httptest.NewRequest("POST", rig.base+"child/cancel", bytes.NewReader(rawJSON(map[string]any{"childSessionId": "worker", "runtimeId": runtime})))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req.WithContext(httpx.WithPrincipal(req.Context(), rig.actor)))
		if w.Code != status {
			t.Fatalf("child cancellation got %d %s", w.Code, w.Body)
		}
	}
	post(rt.processID, 409)
	rows := acpV1Frames(t)
	rt.handleLine(rows[0])
	post(rt.processID, 409)
	rt.handleLine([]byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-session-1","update":{"sessionUpdate":"subagent_update","sessionId":"worker","capabilities":{"cancel":{}}}}}`))
	post("previous", 409)
	post(rt.processID, 200)
	rpc := acpV1Reply(t, cancelled)
	if rpc["id"] != nil || rpc["params"].(map[string]any)["sessionId"] != "worker" {
		t.Fatal(rpc)
	}
	rt.handleLine(rows[6])
	post(rt.processID, 409)
}

func TestACPV1ExistingSessionOptionsAndIdentity(t *testing.T) {
	fake := &fakeACPAdapter{onRPC: func(_ string, rpc map[string]any, send func(any)) bool {
		p, _ := rpc["params"].(map[string]any)
		switch rpc["method"] {
		case "initialize":
			send(acpInitializeReply(rpc, map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{
				"loadSession": true, "auth": map[string]any{"status": map[string]any{}},
				"sessionCapabilities": map[string]any{"options": map[string]any{}, "title": map[string]any{}},
			}}))
		case "auth/status":
			send(map[string]any{"jsonrpc": "2.0", "method": "auth/status_update", "params": map[string]any{"state": "authenticated", "accounts": []any{}}})
			send(acpInitializeReply(rpc, map[string]any{"state": "unauthenticated", "accounts": []any{}}))
		case "session/options":
			if p["sessionId"] != "acp-session-1" || p["cwd"] != "/workspace" || p["mcpServers"] != nil {
				t.Error(p)
			}
			send(acpInitializeReply(rpc, map[string]any{"configOptions": []any{map[string]any{"type": "boolean", "id": "preview", "name": "Preview", "currentValue": false}}}))
		case "session/set_title":
			send(acpInitializeReply(rpc, map[string]any{"title": "Normalized"}))
		default:
			return false
		}
		return true
	}}
	rig := newLoginSessionRig(t, fake)
	ctx := context.Background()
	rt, err := rig.h.acp.ensure(ctx, "tenant", rig.key.agent, rig.key.sid)
	if err != nil {
		t.Fatal(err)
	}
	if a := rt.snapshot()["authStatus"].(map[string]any); a["state"] != "authenticated" {
		t.Fatal(a)
	}
	router := chi.NewRouter()
	rig.h.registerACP(router)
	get := func(sid string, code int) map[string]any {
		t.Helper()
		req := httptest.NewRequest("GET", "/agents/"+rig.key.agent+"/acp/options?profileId=codex&sessionId="+sid+"&project=unrelated", nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req.WithContext(httpx.WithPrincipal(req.Context(), rig.actor)))
		if w.Code != code {
			t.Fatalf("options: %d %s", w.Code, w.Body)
		}
		var result map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	get("missing", http.StatusNotFound)
	if fake.has("session/options") {
		t.Fatal("queried an unauthorized session")
	}
	if settings := get(rig.key.sid, http.StatusOK); settings["source"] != "agent" || !strings.Contains(string(rawJSON(settings)), `"preview"`) {
		t.Fatal(settings)
	}
	if _, err := rig.h.store.UpdateSession(ctx, "tenant", rig.key.agent, rig.key.sid, map[string]any{"title": "Edited"}); err != nil {
		t.Fatal(err)
	}
	rig.h.userRenamedACPSession(ctx, "tenant", rig.key.agent, rig.key.sid, "Edited")
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(time.Millisecond) {
		s, err := rig.h.store.GetSession(ctx, "tenant", rig.key.agent, rig.key.sid)
		if err != nil {
			t.Fatal(err)
		}
		if s.Title == "Normalized" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(s.Title)
		}
	}
	if err := rt.close(nil); err != nil {
		t.Fatal(err)
	}
	if settings := get(rig.key.sid, http.StatusOK); settings["source"] != "snapshot" || settings["models"].(map[string]any)["currentId"] != "small" {
		t.Fatal(settings)
	}
}

func TestACPV1RemoteSessions(t *testing.T) {
	fake := &fakeACPAdapter{onRPC: func(_ string, rpc map[string]any, send func(any)) bool {
		switch rpc["method"] {
		case "initialize":
			send(acpInitializeReply(rpc, map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"sessionCapabilities": map[string]any{"list": map[string]any{}, "delete": map[string]any{}}}}))
		case "session/list":
			if p := rpc["params"].(map[string]any); p["cwd"] != "/workspace" || p["cursor"] != " a+b/== " {
				t.Error(p)
			}
			send(acpInitializeReply(rpc, map[string]any{"sessions": []any{map[string]any{"sessionId": "old", "cwd": "/workspace"}, map[string]any{"sessionId": "other", "cwd": "/other"}, map[string]any{"sessionId": "acp-session-1", "cwd": "/workspace"}}}))
		case "session/delete":
			if rpc["params"].(map[string]any)["sessionId"] != "old" {
				t.Error(rpc)
			}
			send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "error": map[string]any{"code": -32002, "message": "absent"}})
		default:
			return false
		}
		return true
	}}
	rig := newLoginSessionRig(t, fake)
	if _, err := rig.h.acp.ensure(context.Background(), "tenant", rig.key.agent, rig.key.sid); err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	rig.h.registerACP(router)
	post := func(action string, body any, status int) []byte {
		req := httptest.NewRequest("POST", rig.base+"remote/"+action, bytes.NewReader(rawJSON(body)))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req.WithContext(httpx.WithPrincipal(req.Context(), rig.actor)))
		if w.Code != status {
			t.Fatalf("%s %d %s", action, w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	var page struct{ Sessions []map[string]any }
	if err := json.Unmarshal(post("list", map[string]any{"cursor": " a+b/== "}, 200), &page); err != nil || len(page.Sessions) != 2 || page.Sessions[1]["token"] != nil {
		t.Fatal(page, err)
	}
	body := map[string]any{"token": page.Sessions[0]["token"]}
	post("delete", body, 409)
	if fake.has("session/delete") {
		t.Fatal("deleted without consent")
	}
	body["confirm"] = true
	post("delete", body, 200)
	post("delete", body, 409)
}

func TestACPV1Restoration(t *testing.T) {
	for _, method := range []string{"session/load", "session/resume"} {
		t.Run(method, func(t *testing.T) {
			fake := &fakeACPAdapter{onRPC: func(_ string, rpc map[string]any, send func(any)) bool {
				params, _ := rpc["params"].(map[string]any)
				switch rpc["method"] {
				case "initialize":
					sessions := map[string]any{"additionalDirectories": map[string]any{}, "options": map[string]any{}}
					if method == "session/resume" {
						sessions["resume"] = map[string]any{}
					}
					send(acpInitializeReply(rpc, map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"loadSession": true, "sessionCapabilities": sessions}}))
				case "session/options", method:
					if params["sessionId"] != "root" || params["cwd"] != "/workspace/projects/one" || string(rawJSON(params["additionalDirectories"])) != `["/workspace/projects/two"]` {
						t.Error(params)
					}
					if rpc["method"] == "session/options" {
						send(acpInitializeReply(rpc, map[string]any{"configOptions": []any{map[string]any{"type": "boolean", "category": "speed", "id": "fast", "name": "Fast", "currentValue": false}}}))
						return true
					}
					if string(rawJSON(params["configOptions"])) != `[{"configId":"fast","type":"boolean","value":true}]` {
						t.Error(params)
					}
					update := func(u map[string]any) {
						send(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "root", "update": u}})
					}
					update(map[string]any{"sessionUpdate": "subagent_update", "sessionId": "child", "state": map[string]any{"state": "requires_action"}, "capabilities": map[string]any{"cancel": map[string]any{}}})
					if method == "session/load" {
						for _, chunk := range []string{"hello", " world"} {
							update(map[string]any{"sessionUpdate": "agent_message_chunk", "messageId": "historic", "content": map[string]any{"type": "text", "text": chunk}})
						}
						update(map[string]any{"sessionUpdate": "notice", "title": "should not replay"})
					}
					send(acpInitializeReply(rpc, map[string]any{}))
				default:
					return false
				}
				return true
			}}
			m, a, s := acpAuthHarness(t, fake)
			ctx := context.Background()
			project := "one"
			s.Project = &project
			for _, slug := range []string{"one", "two"} {
				if err := m.h.deps.Gorm.Exec(`INSERT INTO space_projects(id,tenant_id,space_id,slug,name,created_at,updated_at) VALUES(?,'tenant',?,?,?,'now','now')`, slug, a.SpaceID, slug, slug).Error; err != nil {
					t.Fatal(err)
				}
			}
			for _, invalid := range [][]string{{"one"}, {"two", "two"}, {"../two"}, {"missing"}} {
				if _, err := m.h.acpAdditionalRoots(ctx, "tenant", a.SpaceID, project, invalid); err == nil {
					t.Fatal(invalid)
				}
			}
			s.Origin = json.RawMessage(`{"acpAdditionalProjects":["two"],"acpRuntimeState":{"config":{"fast":true}}}`)
			for i := 0; i < 2; i++ {
				rt, err := m.start(ctx, "tenant", a.ID, s.ID, "codex", "root", s, map[string]any{"command": "adapter"})
				if err != nil {
					t.Fatal(err)
				}
				rt.mu.Lock()
				child := rt.subagents["child"]
				current := child.active() && child.cancel
				rt.mu.Unlock()
				if child == nil || current != (method == "session/resume") {
					t.Errorf("invalid restoration state %v", child)
				}
				if _, err = rt.sessionPath("child", "/workspace/projects/two/main.go"); err != nil {
					t.Fatal(err)
				}
				if _, err = rt.sessionPath("child", "/workspace/projects/other"); err == nil {
					t.Fatal("ungranted project")
				}
				if err = rt.close(nil); err != nil {
					t.Fatal(err)
				}
			}
			events, err := m.h.store.ListEvents(ctx, "tenant", a.ID, s.ID, 0, 500)
			if err != nil {
				t.Fatal(err)
			}
			n := 0
			for _, e := range eventsOfType(events, "run_log") {
				if e["message"] == "should not replay" {
					t.Fatal(e)
				}
				if e["message"] == "hello world" {
					n++
				}
			}
			if method == "session/load" && n != 1 {
				t.Errorf("history replay count %d", n)
			}
		})
	}
}

func TestACPV1Attachments(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	h := builtinToolHarness(t, d, "rnr_acp-attachments", func(method string, params map[string]any) (any, error) {
		if method == "sys.info" {
			return map[string]any{"storageRoot": "/srv/zakura", "version": "test", "kind": "computer", "capabilities": map[string]any{"host": true}}, nil
		}
		if method != "host.fs.read" || !strings.HasPrefix(fmt.Sprint(params["path"]), "/uploads/u-") {
			return nil, fmt.Errorf("unexpected path %v", params)
		}
		return map[string]any{"content": "hello"}, nil
	})
	runner, _ := h.hub.get("node")
	rt := &acpLiveRuntime{manager: &acpRuntimeManager{h: h}, runner: runner, spaceID: "space", sid: "session", workingDir: "/workspace/projects/test", state: map[string]any{}}
	ctx := context.WithValue(context.Background(), acpAttachmentsKey{}, json.RawMessage(`[{"id":"u","path":"/uploads/u-p.png","mime":"image/png"},{"id":"u","path":"/uploads/u-a.wav","mime":"audio/wav"},{"id":"u","path":"/uploads/u-b.txt","mime":"text/plain"},{"path":"/projects/test/large #1.txt","size":10000000},{"path":"/projects/private/x"},{"path":"../secret"}]`))
	for _, enabled := range []bool{false, true} {
		rt.state["promptCapabilities"] = map[string]any{"image": enabled, "audio": enabled, "embeddedContext": enabled}
		blocks := rt.attachmentBlocks(ctx)
		if len(blocks) != 4 {
			t.Fatal(blocks)
		}
		for i, want := range []string{"image", "audio", "resource", "resource_link"} {
			if !enabled && i < 3 {
				want = "text"
			}
			if blocks[i].(map[string]any)["type"] != want {
				t.Error(blocks)
			}
		}
		if blocks[3].(map[string]any)["uri"] != "file:///workspace/projects/test/large%20%231.txt" {
			t.Fatal(blocks)
		}
	}
	rt.sid = acpTaskPrefix + "task"
	if len(rt.attachmentBlocks(ctx)) > 0 {
		t.Fatal("task received non-text attachments")
	}
}

func TestACPV1ExplicitPermission(t *testing.T) {
	for _, choice := range []string{"second", "persist", "cancel"} {
		t.Run(choice, func(t *testing.T) {
			replies := make(chan map[string]any, 2)
			rt, events := acpUpdateRig(t, &fakeACPAdapter{onRPC: func(_ string, rpc map[string]any, _ func(any)) bool {
				if rpc["method"] == nil {
					replies <- rpc
					return true
				}
				return false
			}})
			rt.handleLine(acpV1Frames(t)[0])
			rt.handleLine([]byte(`{"jsonrpc":"2.0","method":"session/request_permission","id":"p","params":{"sessionId":"worker","toolCall":{"toolCallId":"call","kind":"read"},"options":[{"optionId":"first","kind":"allow_once","name":"One"},{"optionId":"second","kind":"allow_once","name":"Two"},{"optionId":"persist","kind":"allow_always","name":"Remember"},{"optionId":"no","kind":"reject_once","name":"No"}]}}`))
			store := rt.manager.h.store
			id := waitApproval(t, store, rt.sid)
			items := eventsOfType(events(), "tool_approval_request")
			if len(items) != 1 || items[0]["childSessionId"] != "worker" || len(items[0]["options"].([]any)) != 4 {
				t.Fatal(items)
			}
			settle := func(option, decision string) error {
				return store.settleApproval(context.WithValue(context.Background(), acpSelectedOptionKey{}, option), rt.tenantID, rt.agentID, rt.sid, id, decision, "user", false)
			}
			if settle("no", "approved") == nil || settle("unknown", "approved") == nil {
				t.Fatal("invented option accepted")
			}
			if choice == "cancel" {
				acpUpdate(rt, map[string]any{"sessionUpdate": "subagent_update", "sessionId": "worker", "state": map[string]any{"state": "idle", "stopReason": "cancelled"}})
			} else if err := settle(choice, "approved"); err != nil {
				t.Fatal(err)
			}
			result := acpV1Reply(t, replies)
			out := result["result"].(map[string]any)["outcome"].(map[string]any)
			if choice == "cancel" {
				if out["outcome"] != "cancelled" {
					t.Fatal(out)
				}
			} else if out["optionId"] != choice {
				t.Fatal(out)
			}
		})
	}
}
