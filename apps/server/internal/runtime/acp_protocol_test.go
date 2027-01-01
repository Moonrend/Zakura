// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func acpInitializeReply(rpc map[string]any, result map[string]any) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "result": result}
}

func TestACPInitializeAdvertisesCurrentV1Capabilities(t *testing.T) {
	var mu sync.Mutex
	var params map[string]any
	fake := &fakeACPAdapter{}
	fake.onRPC = func(_ string, rpc map[string]any, _ func(any)) bool {
		if rpc["method"] == "initialize" {
			mu.Lock()
			params, _ = rpc["params"].(map[string]any)
			mu.Unlock()
		}
		return false
	}
	m, a, s := acpAuthHarness(t, fake)
	rt, err := m.ensure(context.Background(), "tenant", a.ID, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.close(nil)
	mu.Lock()
	defer mu.Unlock()
	if params["protocolVersion"] != float64(1) {
		t.Fatalf("protocol version = %v", params["protocolVersion"])
	}
	caps, _ := params["clientCapabilities"].(map[string]any)
	if auth, _ := caps["auth"].(map[string]any); auth["terminal"] != false {
		t.Fatal("host transport advertised interactive login")
	}
	session, _ := caps["session"].(map[string]any)
	for _, key := range []string{"compaction", "notices"} {
		if _, ok := session[key].(map[string]any); !ok {
			t.Fatalf("session.%s not advertised: %#v", key, caps)
		}
	}
	if _, ok := caps["subagents"].(map[string]any); !ok {
		t.Fatalf("subagents not advertised: %#v", caps)
	}
	if _, ok := caps["plan"].(map[string]any); !ok {
		t.Fatalf("plan operations not advertised: %#v", caps)
	}
	if fake.has("notifications/initialized") {
		t.Fatal("sent the MCP notifications/initialized notification over ACP")
	}
}

func TestACPInitializeRejectsUnsupportedProtocolVersion(t *testing.T) {
	for _, tc := range []struct {
		version any
		ok      bool
	}{{1, true}, {nil, true}, {2, false}, {0, false}, {"2025-06-18", false}} {
		t.Run(fmt.Sprint(tc.version), func(t *testing.T) {
			fake := &fakeACPAdapter{}
			fake.onRPC = func(_ string, rpc map[string]any, send func(any)) bool {
				if rpc["method"] != "initialize" {
					return false
				}
				result := map[string]any{"agentCapabilities": map[string]any{}, "authMethods": []any{}}
				if tc.version != nil {
					result["protocolVersion"] = tc.version
				}
				send(acpInitializeReply(rpc, result))
				return true
			}
			m, a, s := acpAuthHarness(t, fake)
			rt, err := m.ensure(context.Background(), "tenant", a.ID, s.ID)
			if rt != nil {
				defer rt.close(nil)
			}
			if tc.ok != (err == nil) || !tc.ok && !strings.Contains(err.Error(), "protocol version") {
				t.Fatalf("version %v: %v", tc.version, err)
			}
			if !tc.ok && fake.has("session/new") {
				t.Fatal("opened a session after a failed version negotiation")
			}
		})
	}
}

func TestACPRestorePrefersSessionResume(t *testing.T) {
	for _, tc := range []struct {
		name         string
		load         bool
		resumeCode   int
		wantLoad     bool
		wantNew      bool
		wantRestored bool
	}{
		{name: "resume", load: true, wantRestored: true},
		{name: "resume only", load: false, wantRestored: true},
		{name: "resume unimplemented", load: true, resumeCode: -32601, wantLoad: true, wantRestored: true},
		{name: "resume unknown session", load: false, resumeCode: -32002, wantNew: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeACPAdapter{}
			fake.onRPC = func(_ string, rpc map[string]any, send func(any)) bool {
				switch rpc["method"] {
				case "initialize":
					send(acpInitializeReply(rpc, map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"loadSession": tc.load, "sessionCapabilities": map[string]any{"resume": map[string]any{}}}, "authMethods": []any{}}))
					return true
				case "session/resume":
					params, _ := rpc["params"].(map[string]any)
					if params["sessionId"] != "native-old" || params["cwd"] == nil || params["mcpServers"] == nil {
						t.Errorf("resume params: %#v", params)
					}
					if tc.resumeCode != 0 {
						send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "error": map[string]any{"code": tc.resumeCode, "message": "rejected", "data": map[string]any{"sessionId": "native-old"}}})
					} else {
						send(acpInitializeReply(rpc, map[string]any{"configOptions": []any{map[string]any{"id": "model", "type": "select", "currentValue": "small", "options": []any{map[string]any{"value": "small", "name": "Small"}}}}}))
					}
					return true
				case "session/load":
					send(acpInitializeReply(rpc, map[string]any{}))
					return true
				}
				return false
			}
			m, a, s := acpAuthHarness(t, fake)
			ctx := context.Background()
			profile, err := m.h.acpProfile(ctx, "tenant", a.ID, "codex")
			if err != nil {
				t.Fatal(err)
			}
			startup, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			rt, err := m.start(startup, "tenant", a.ID, s.ID, "codex", "native-old", s, profile)
			if rt != nil {
				defer rt.close(nil)
			}
			if err != nil {
				t.Fatal(err)
			}
			if !fake.has("session/resume") || fake.has("session/load") != tc.wantLoad || fake.has("session/new") != tc.wantNew {
				t.Fatalf("methods: resume=%v load=%v new=%v", fake.has("session/resume"), fake.has("session/load"), fake.has("session/new"))
			}
			snapshot := rt.snapshot()
			if restored := snapshot["acpSessionId"] == "native-old"; restored != tc.wantRestored {
				t.Fatalf("restored=%v snapshot=%v", restored, snapshot["acpSessionId"])
			}
			if !tc.wantRestored && snapshot["historyWarning"] != acpHistoryLostNotice {
				t.Fatal("missing history warning after an unknown session")
			}
			if !rt.restorable() {
				t.Fatal("a resumable runtime must be reapable when idle")
			}
		})
	}
}

func TestACPSessionGoneRecognizesResourceNotFound(t *testing.T) {
	for _, tc := range []struct {
		data string
		want bool
	}{
		{``, true},
		{`null`, true},
		{`{}`, true},
		{`{"sessionId":"old"}`, true},
		{`{"sessionId":"other"}`, false},
		{`{"path":"/workspace/model.json"}`, false},
		{`"gone"`, false},
	} {
		err := &acpRPCError{Code: -32002, Message: "Resource not found", Data: json.RawMessage(tc.data)}
		if got := acpSessionGone(err, "old"); got != tc.want {
			t.Errorf("data %q: gone=%v", tc.data, got)
		}
	}
	for data, want := range map[string]bool{`{"reason":"model_provider_mismatch"}`: true, `{"reason":"model_provider_not_configured"}`: true, `{"reason":"other"}`: false, ``: false} {
		if got := acpSessionGone(&acpRPCError{Code: -32600, Message: "Invalid request", Data: json.RawMessage(data)}, "old"); got != want {
			t.Errorf("-32600 %q: gone=%v", data, got)
		}
	}
	if cmd := strings.Join(acpLoginCommand("codex"), " "); !strings.Contains(cmd, "command -v codex") || !strings.Contains(cmd, "exec codex login --device-auth") {
		t.Errorf("codex login must prefer the CLI on PATH: %s", cmd)
	}
	if acpSessionGone(&acpRPCError{Code: -32603, Message: "Resource not found"}, "old") {
		t.Fatal("an internal error is not evidence of a missing session")
	}
}

// acpUpdateRig starts a runtime with an active Run so session/update
// notifications are persisted as they are during a prompt turn.
func acpUpdateRig(t *testing.T, fake *fakeACPAdapter) (*acpLiveRuntime, func() []Event) {
	t.Helper()
	m, a, s := acpAuthHarness(t, fake)
	ctx := context.Background()
	rt, err := m.ensure(ctx, "tenant", a.ID, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.close(nil) })
	run, err := m.h.store.StartRun(ctx, "tenant", a.ID, s.ID, "hello", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	rt.mu.Lock()
	rt.currentRunID = run.ID
	rt.assistant.Reset()
	rt.assistantID, rt.thoughtID = "first", "thought"
	rt.mu.Unlock()
	return rt, func() []Event {
		events, err := m.h.store.ListEvents(ctx, "tenant", a.ID, s.ID, 0, 200)
		if err != nil {
			t.Fatal(err)
		}
		return events
	}
}

func acpUpdate(rt *acpLiveRuntime, update map[string]any) {
	rt.handleUpdate(map[string]any{"sessionId": "acp-session-1", "update": update})
}

func eventsOfType(events []Event, kinds ...string) []map[string]any {
	out := []map[string]any{}
	for _, e := range events {
		for _, kind := range kinds {
			if e.Type == kind {
				var payload map[string]any
				_ = json.Unmarshal(e.Payload, &payload)
				payload["@type"] = e.Type
				out = append(out, payload)
			}
		}
	}
	return out
}

func TestACPUpdatesMessageIDsCompactionPlansAndUnknownKinds(t *testing.T) {
	rt, events := acpUpdateRig(t, &fakeACPAdapter{})
	chunk := func(id, text string) map[string]any {
		return map[string]any{"sessionUpdate": "agent_message_chunk", "messageId": id, "content": map[string]any{"type": "text", "text": text}}
	}
	acpUpdate(rt, chunk("m1", "Hello "))
	acpUpdate(rt, chunk("m1", "there."))
	acpUpdate(rt, map[string]any{"sessionUpdate": "future_update_kind", "payload": map[string]any{"x": 1}})
	acpUpdate(rt, map[string]any{"sessionUpdate": "subagent_update", "sessionId": "child"})
	acpUpdate(rt, chunk("m2", "Second message"))
	acpUpdate(rt, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": " continues"}})

	acpUpdate(rt, map[string]any{"sessionUpdate": "compaction_update", "compactionId": "cmp_1", "status": "in_progress"})
	acpUpdate(rt, map[string]any{"sessionUpdate": "compaction_summary_chunk", "compactionId": "cmp_1", "content": map[string]any{"type": "text", "text": "## Retained"}})
	acpUpdate(rt, map[string]any{"sessionUpdate": "compaction_summary_chunk", "compactionId": "cmp_1", "content": map[string]any{"type": "text", "text": " context"}})
	acpUpdate(rt, map[string]any{"sessionUpdate": "compaction_update", "compactionId": "cmp_1", "status": "completed"})
	acpUpdate(rt, map[string]any{"sessionUpdate": "compaction_update", "compactionId": "cmp_1", "status": "completed", "summary": []any{map[string]any{"type": "text", "text": "late"}}})
	acpUpdate(rt, map[string]any{"sessionUpdate": "compaction_update", "compactionId": "cmp_2", "status": "failed", "summary": nil, "error": "context too large"})

	acpUpdate(rt, map[string]any{"sessionUpdate": "plan_update", "plan": map[string]any{"type": "items", "planId": "p1", "entries": []any{map[string]any{"content": "Write tests", "priority": "high", "status": "in_progress"}}}})
	acpUpdate(rt, map[string]any{"sessionUpdate": "plan_update", "plan": map[string]any{"type": "markdown", "planId": "p2", "content": "# Plan"}})
	acpUpdate(rt, map[string]any{"sessionUpdate": "plan_removed", "planId": "unknown"})
	acpUpdate(rt, map[string]any{"sessionUpdate": "plan_removed", "planId": "p1"})

	acpUpdate(rt, map[string]any{"sessionUpdate": "notice", "severity": "warning", "title": "MCP server unavailable", "description": "Continuing without it."})
	acpUpdate(rt, map[string]any{"sessionUpdate": "notice", "severity": "_vendor", "title": "Custom"})
	acpUpdate(rt, map[string]any{"sessionUpdate": "notice", "severity": "error"})

	all := events()
	notices := []map[string]any{}
	for _, entry := range eventsOfType(all, "run_log") {
		if data, _ := entry["data"].(map[string]any); data["source"] == "acp-notice" {
			notices = append(notices, entry)
		}
	}
	if len(notices) != 2 || notices[0]["level"] != "warn" || notices[0]["message"] != "MCP server unavailable: Continuing without it." || notices[1]["level"] != "info" || notices[1]["data"].(map[string]any)["severity"] != "_vendor" {
		t.Fatalf("notices: %#v", notices)
	}
	messages := eventsOfType(all, "assistant_message")
	if len(messages) != 1 || messages[0]["content"] != "Hello there." || messages[0]["messageId"] != "first" {
		t.Fatalf("changed messageId did not finish the first message: %#v", messages)
	}
	deltas := eventsOfType(all, "assistant_delta")
	if len(deltas) != 4 || deltas[0]["messageId"] != "first" || deltas[2]["messageId"] == "first" || deltas[3]["messageId"] != deltas[2]["messageId"] {
		t.Fatalf("deltas: %#v", deltas)
	}
	rt.mu.Lock()
	tail := rt.assistant.String()
	rt.mu.Unlock()
	if tail != "Second message continues" {
		t.Fatalf("final message = %q", tail)
	}

	compactions := eventsOfType(all, "context_compacting", "context_compacted")
	// A single terminal compaction_update is a complete compaction.
	if len(compactions) != 6 {
		t.Fatalf("compaction events: %#v", compactions)
	}
	if compactions[0]["@type"] != "context_compacting" || compactions[1]["delta"] != "## Retained" || compactions[2]["delta"] != " context" || compactions[3]["@type"] != "context_compacted" || compactions[3]["summary"] != "## Retained context" || compactions[3]["failed"] != false || compactions[4]["summary"] != "late" {
		t.Fatalf("completed compaction: %#v", compactions[:5])
	}
	if compactions[5]["@type"] != "context_compacted" || compactions[5]["failed"] != true || compactions[5]["error"] != "context too large" || compactions[5]["summary"] != "" {
		t.Fatalf("failed compaction: %#v", compactions[5])
	}

	plans := eventsOfType(all, "acp_plan")
	if len(plans) != 3 {
		t.Fatalf("plans: %#v", plans)
	}
	first, _ := plans[0]["entries"].([]any)
	if plans[0]["planId"] != "p1" || plans[0]["type"] != "items" || len(first) != 1 || first[0].(map[string]any)["content"] != "Write tests" {
		t.Fatalf("plan_update entries were not read from plan: %#v", plans[0])
	}
	if plans[1]["planId"] != "p2" || plans[1]["type"] != "markdown" || plans[1]["content"] != "# Plan" {
		t.Fatalf("markdown plan: %#v", plans[1])
	}
	if plans[2]["planId"] != "p1" || plans[2]["removed"] != true {
		t.Fatalf("plan_removed: %#v (an unknown ID must be ignored)", plans[2])
	}
	if rt.isClosed() {
		t.Fatal("an unknown update kind broke the session")
	}
}

func TestACPToolResultEmbedsClientTerminalOutput(t *testing.T) {
	rt, events := acpUpdateRig(t, &fakeACPAdapter{})
	rt.mu.Lock()
	rt.terminals["term-1"] = &acpTerminal{id: "term-1", output: "ok: 3 passed\n", done: make(chan struct{})}
	rt.mu.Unlock()
	acpUpdate(rt, map[string]any{"sessionUpdate": "tool_call", "toolCallId": "call-1", "title": "Run tests", "kind": "execute", "status": "in_progress", "content": []any{map[string]any{"type": "terminal", "terminalId": "term-1"}}})
	acpUpdate(rt, map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "call-1", "status": "completed"})
	acpUpdate(rt, map[string]any{"sessionUpdate": "tool_call", "toolCallId": "call-2", "title": "Inline", "kind": "execute", "status": "completed", "content": []any{map[string]any{"type": "terminal", "terminalId": "term-1"}}})
	acpUpdate(rt, map[string]any{"sessionUpdate": "tool_call", "toolCallId": "call-3", "title": "Released", "kind": "execute", "status": "completed", "content": []any{map[string]any{"type": "terminal", "terminalId": "gone"}}})
	results := eventsOfType(events(), "tool_call_result")
	if len(results) != 3 {
		t.Fatalf("results: %#v", results)
	}
	for i, want := range []string{"ok: 3 passed\n", "ok: 3 passed\n", "Released"} {
		if results[i]["resultText"] != want {
			t.Fatalf("result %d = %#v", i, results[i])
		}
	}
	rt.mu.Lock()
	remembered := len(rt.toolTerminals)
	rt.mu.Unlock()
	if remembered != 0 {
		t.Fatalf("finished tools left %d terminal mappings", remembered)
	}
}

func TestACPCancelRequestAndUnknownMethods(t *testing.T) {
	replies := make(chan map[string]any, 8)
	fake := &fakeACPAdapter{onRPC: func(_ string, rpc map[string]any, _ func(any)) bool {
		if rpc["method"] == nil {
			replies <- rpc
			return true
		}
		return false
	}}
	rt, events := acpUpdateRig(t, fake)
	next := func() map[string]any {
		select {
		case reply := <-replies:
			return reply
		case <-time.After(3 * time.Second):
			t.Fatal("no reply")
			return nil
		}
	}

	rt.handleLine([]byte(`{"jsonrpc":"2.0","id":"ext","method":"_vendor/custom","params":{}}`))
	if reply := next(); reply["id"] != "ext" || reply["error"].(map[string]any)["code"] != float64(-32601) {
		t.Fatalf("extension request: %#v", reply)
	}

	rt.queueDecision(context.Background(), "elicitation/create", json.RawMessage(`7`), map[string]any{"sessionId": "acp-session-1", "mode": "form", "message": "Name?", "requestedSchema": map[string]any{"type": "object", "properties": map[string]any{"name": map[string]any{"type": "string"}}}})
	rt.handleLine([]byte(`{"jsonrpc":"2.0","method":"$/cancel_request","params":{"requestId":7}}`))
	if reply := next(); reply["id"] != float64(7) || reply["result"].(map[string]any)["action"] != "cancel" {
		t.Fatalf("cancelled elicitation: %#v", reply)
	}
	if resolved := eventsOfType(events(), "elicitation_resolved"); len(resolved) != 1 || resolved[0]["cancelled"] != true {
		t.Fatalf("elicitation card not closed: %#v", resolved)
	}
	if err := rt.resolveDecision(map[string]any{"requestId": "7", "action": "accept"}, false); err == nil {
		t.Fatal("cancelled elicitation still accepted a decision")
	}

	rt.mu.Lock()
	rt.terminals["wait"] = &acpTerminal{id: "wait", done: make(chan struct{})}
	rt.mu.Unlock()
	rt.handleLine([]byte(`{"jsonrpc":"2.0","id":"w1","method":"terminal/wait_for_exit","params":{"sessionId":"acp-session-1","terminalId":"wait"}}`))
	for deadline := time.Now().Add(3 * time.Second); !rt.callbackTracked("w1"); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("callback was not registered")
		}
	}
	rt.handleLine([]byte(`{"jsonrpc":"2.0","method":"$/cancel_request","params":{"requestId":"w1"}}`))
	if reply := next(); reply["id"] != "w1" || reply["error"].(map[string]any)["code"] != float64(-32800) {
		t.Fatalf("cancelled callback: %#v", reply)
	}

	rt.handleLine([]byte(`{"jsonrpc":"2.0","id":"o1","method":"terminal/output","params":{"sessionId":"acp-session-1","terminalId":"missing"}}`))
	if reply := next(); reply["error"].(map[string]any)["code"] != float64(-32002) {
		t.Fatalf("unknown terminal: %#v", reply)
	}
	rt.handleLine([]byte(`{"jsonrpc":"2.0","method":"$/cancel_request","params":{"requestId":"never-sent"}}`))
	rt.handleLine([]byte(`{"jsonrpc":"2.0","method":"elicitation/complete","params":{"elicitationId":"e1"}}`))
	if rt.isClosed() {
		t.Fatal("notification broke the session")
	}
}

func (rt *acpLiveRuntime) callbackTracked(key string) bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.callbackCancels[key] != nil
}
