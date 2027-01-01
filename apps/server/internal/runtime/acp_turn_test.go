// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestACPQueuedFollowupWaitsForDelayedCancel(t *testing.T) {
	started, release, next := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var promptID any
	var prompts atomic.Int32
	fake := &fakeACPAdapter{onRPC: func(_ string, rpc map[string]any, send func(any)) bool {
		switch rpc["method"] {
		case "session/prompt":
			if prompts.Add(1) == 1 {
				promptID = rpc["id"]
				close(started)
			} else {
				send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "result": map[string]any{"stopReason": "end_turn"}})
				close(next)
			}
			return true
		case "session/cancel":
			select {
			case <-release:
			case <-time.After(time.Second):
			}
			send(map[string]any{"jsonrpc": "2.0", "id": promptID, "result": map[string]any{"stopReason": "cancelled"}})
			return true
		}
		return false
	}}
	m, a, s := acpAuthHarness(t, fake)
	rt := ensureSupervisorRuntime(t, m, a, s)
	svc := m.h.service
	svc.cancelGrace = 10 * time.Millisecond
	svc.acpRunner = func(ctx context.Context, _, _, _, run, content string) error { return rt.prompt(ctx, run, content) }
	ctx := context.Background()
	if _, _, err := svc.StartTurn(ctx, "tenant", a.ID, s.ID, "first", nil, nil, false); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("missing first prompt")
	}
	if _, q, err := svc.StartTurn(ctx, "tenant", a.ID, s.ID, "second", nil, nil, true); err != nil || q == nil {
		t.Fatal("not queued", err)
	}
	if run, err := svc.Cancel(ctx, "tenant", a.ID, s.ID); err != nil || run.Status != "running" {
		t.Fatal("settled before ack", run.Status, err)
	}
	close(release)
	select {
	case <-next:
	case <-time.After(3 * time.Second):
		t.Fatal("queued followup lost")
	}
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		current, err := m.h.store.GetSession(ctx, "tenant", a.ID, s.ID)
		if err == nil && current.ActiveRunID == nil && prompts.Load() == 2 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("followup failed to settle")
}

func TestACPStopOnlyAcceptsOriginalPromptReply(t *testing.T) {
	replies := make(chan acpRPCReply, 1)
	rt := &acpLiveRuntime{pending: map[string]chan acpRPCReply{"7": replies}}
	rt.handleLine([]byte(`{"jsonrpc":"2.0","id":"other","result":{"stopReason":"cancelled"}}`))
	rt.handleLine([]byte(`{"jsonrpc":"2.0","id":7,"result":{"stopReason":"cancelled"}}`))
	if len(replies) != 0 {
		t.Fatal("different request acknowledged a Stop")
	}
	rt.handleLine([]byte(`{"jsonrpc":"2.0","id":"7","error":{"code":-32800,"message":"Request cancelled"}}`))
	if len(replies) != 1 || !(<-replies).cancelled() {
		t.Fatal("RequestCancelled for the original prompt was not recognized")
	}
	for _, reply := range []acpRPCReply{
		{err: &acpRPCError{Code: -32603, Message: "cancelled"}},
		{result: json.RawMessage(`{"stopReason":"end_turn"}`)},
		{result: json.RawMessage(`null`)},
	} {
		if reply.cancelled() {
			t.Fatal("inconclusive reply allowed process reuse")
		}
	}
}

func TestACPStopAcknowledgedAfterFormCancellationReusesProcess(t *testing.T) {
	started := make(chan struct{})
	var prompts, cancels, forms atomic.Int32
	var promptID any // accessed only on the fake runner's read loop
	fake := &fakeACPAdapter{onRPC: func(_ string, rpc map[string]any, send func(any)) bool {
		switch rpc["method"] {
		case "session/prompt":
			if prompts.Add(1) == 1 {
				promptID = rpc["id"]
				close(started)
			} else {
				send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "result": map[string]any{"stopReason": "end_turn"}})
			}
			return true
		case "session/cancel":
			if _, isRequest := rpc["id"]; !isRequest {
				cancels.Add(1)
			}
			return true // no acknowledgement until the pending form unwinds
		}
		if rpc["id"] == "open-form" {
			result, _ := rpc["result"].(map[string]any)
			if result["action"] == "cancel" && cancels.Load() == 1 {
				forms.Add(1)
				send(map[string]any{"jsonrpc": "2.0", "id": promptID, "result": map[string]any{"stopReason": "cancelled"}})
			}
			return true
		}
		return false
	}}
	m, a, s := acpAuthHarness(t, fake)
	rt := ensureSupervisorRuntime(t, m, a, s)
	ctx := context.Background()
	run, err := m.h.store.StartRun(ctx, "tenant", a.ID, s.ID, "first", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	request, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- rt.prompt(request, run.ID, "first") }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("first prompt not sent")
	}
	rt.queueDecision(ctx, "elicitation/create", json.RawMessage(`"open-form"`), map[string]any{"sessionId": "acp-session-1", "mode": "form", "message": "Confirm?", "requestedSchema": map[string]any{"type": "object", "properties": map[string]any{}}})
	stop()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("stop returned %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("stop did not finish")
	}
	if forms.Load() != 1 || cancels.Load() != 1 || prompts.Load() != 1 || rt.isClosed() || rt.snapshot()["state"] != "idle" {
		t.Fatalf("cancel did not settle on original transport: forms=%d cancels=%d prompts=%d state=%v", forms.Load(), cancels.Load(), prompts.Load(), rt.snapshot())
	}
	if err := rt.resolveDecision(map[string]any{"requestId": "open-form", "action": "accept"}, false); err == nil {
		t.Fatal("late response to cancelled form was accepted")
	}
	if err := m.h.store.FinishRun(ctx, "tenant", a.ID, s.ID, run.ID, "cancelled", nil, nil); err != nil {
		t.Fatal(err)
	}
	if next := ensureSupervisorRuntime(t, m, a, s); next != rt {
		t.Fatal("confirmed stop unnecessarily replaced the process")
	}
	second, err := m.h.store.StartRun(ctx, "tenant", a.ID, s.ID, "second", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.prompt(ctx, second.ID, "second"); err != nil || prompts.Load() != 2 {
		t.Fatalf("next turn after Stop: count=%d err=%v", prompts.Load(), err)
	}
}

func TestACPStopUnwindsPermissionBeforeReuse(t *testing.T) {
	var promptID any
	var cancelSeen, permissionSettled bool // owned by the fake runner's read loop
	fake := &fakeACPAdapter{onRPC: func(_ string, rpc map[string]any, send func(any)) bool {
		switch {
		case rpc["method"] == "session/prompt":
			promptID = rpc["id"]
			send(map[string]any{"jsonrpc": "2.0", "id": "permission", "method": "session/request_permission", "params": map[string]any{
				"sessionId": "acp-session-1", "toolCall": map[string]any{"toolCallId": "call", "kind": "edit"},
				"options": []any{map[string]any{"optionId": "yes", "kind": "allow_once"}},
			}})
		case rpc["method"] == "session/cancel":
			cancelSeen = true
		case rpc["id"] == "permission":
			result, _ := rpc["result"].(map[string]any)
			outcome, _ := result["outcome"].(map[string]any)
			permissionSettled = outcome["outcome"] == "cancelled"
		default:
			return false
		}
		if cancelSeen && permissionSettled {
			send(map[string]any{"jsonrpc": "2.0", "id": promptID, "error": map[string]any{"code": -32800, "message": "Request cancelled"}})
		}
		return true
	}}
	m, a, s := acpAuthHarness(t, fake)
	rt := ensureSupervisorRuntime(t, m, a, s)
	ctx := context.Background()
	run, err := m.h.store.StartRun(ctx, "tenant", a.ID, s.ID, "permission", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	request, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- rt.prompt(request, run.ID, "permission") }()
	approval := waitApproval(t, m.h.store, s.ID)
	stop()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || rt.isClosed() || len(rt.callbackSlots) != 0 {
			t.Fatalf("Stop did not join the approval: err=%v closed=%v", err, rt.isClosed())
		}
	case <-time.After(4 * time.Second):
		t.Fatal("Stop waited on a pending approval")
	}
	row, err := m.h.store.getApproval(ctx, "tenant", a.ID, s.ID, approval)
	if err != nil || row.Status != "cancelled" {
		t.Fatalf("approval was not cancelled: %v %v", row.Status, err)
	}
	if err := m.h.store.settleApproval(ctx, "tenant", a.ID, s.ID, approval, "approved", "user", false); err == nil {
		t.Fatal("late approval authorized a cancelled tool")
	}
}

func TestACPStopDoesNotReuseWhileCallbackStillRunning(t *testing.T) {
	started := make(chan struct{})
	var id any
	fake := &fakeACPAdapter{onRPC: func(_ string, rpc map[string]any, send func(any)) bool {
		switch rpc["method"] {
		case "session/prompt":
			id = rpc["id"]
			close(started)
			return true
		case "session/cancel":
			send(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"stopReason": "cancelled"}})
			return true
		}
		return false
	}}
	m, a, s := acpAuthHarness(t, fake)
	rt := ensureSupervisorRuntime(t, m, a, s)
	run, err := m.h.store.StartRun(context.Background(), "tenant", a.ID, s.ID, "first", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	done := make(chan error, 1)
	go func() { done <- rt.prompt(ctx, run.ID, "first") }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("prompt not sent")
	}
	rt.callbackSlots <- struct{}{}
	stop()
	select {
	case err := <-done:
		if err == nil || !fake.has("session/cancel") || !rt.isClosed() {
			t.Fatalf("retained process with lingering callbacks: %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("callback wait exceeded stop budget")
	}
	if _, err := m.ensure(context.Background(), "tenant", a.ID, s.ID); !errors.Is(err, errACPRuntimeBusy) {
		t.Fatalf("replaced process before its callback finished: %v", err)
	}
	if _, err := m.drainProfile(context.Background(), "tenant", a.SpaceID, rt.profileID, nil); !errors.Is(err, errACPCredentialBusy) {
		t.Fatalf("credentials became writable before callback shutdown: %v", err)
	}
	<-rt.callbackSlots
}

func TestACPLoadFallbackOnlyOnExplicitLoss(t *testing.T) {
	for _, tc := range []struct {
		name    string
		code    int
		message string
		create  bool
	}{
		{"unsupported", -32601, "Method not found", true},
		{"missing", -32603, "Session not found: native-old", true},
		{"invalid mcp", -32602, "Invalid mcpServers", false},
		{"model", -32603, "Model not found", false},
		{"auth", -32000, "Session not found", false},
		{"internal", -32603, "Internal error", false},
		{"no reply", 0, "", false},
		{"exit during load", 0, "", false},
		{"no result", 0, "", false},
		{"null result", 0, "", false},
		{"error in result", 0, "", false},
		{"empty success", 0, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var created atomic.Int32
			fake := &fakeACPAdapter{}
			fake.onRPC = func(process string, rpc map[string]any, send func(any)) bool {
				switch rpc["method"] {
				case "session/load":
					response := map[string]any{"jsonrpc": "2.0", "id": rpc["id"]}
					switch tc.name {
					case "no reply":
						return true
					case "exit during load":
						fake.exit(process)
						return true
					case "no result":
					case "null result":
						response["result"] = nil
					case "error in result":
						response["result"] = map[string]any{"error": "session not found"}
					case "empty success":
						response["result"] = map[string]any{}
					default:
						response["error"] = map[string]any{"code": tc.code, "message": tc.message}
					}
					send(response)
					return true
				case "session/new":
					created.Add(1)
				case "session/prompt":
					send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "result": map[string]any{"stopReason": "end_turn"}})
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
			budget := 3 * time.Second
			if tc.name == "no reply" {
				budget = 500 * time.Millisecond
			}
			startup, cancel := context.WithTimeout(ctx, budget)
			defer cancel()
			rt, err := m.start(startup, "tenant", a.ID, s.ID, "codex", "native-old", s, profile)
			if rt != nil {
				defer rt.close(nil)
			}
			if fake.loadCount() != 1 || tc.create && created.Load() != 1 || !tc.create && created.Load() != 0 {
				t.Fatalf("loads=%d new=%d err=%v", fake.loadCount(), created.Load(), err)
			}
			switch {
			case tc.create:
				if err != nil || rt.snapshot()["historyWarning"] != acpHistoryLostNotice {
					t.Fatalf("missing history warning: %v", err)
				}
				for _, text := range []string{"next", "another"} {
					run, err := m.h.store.StartRun(ctx, "tenant", a.ID, s.ID, text, nil, nil)
					if err != nil {
						t.Fatal(err)
					}
					if err := rt.prompt(ctx, run.ID, text); err != nil {
						t.Fatal(err)
					}
				}
			case tc.name == "empty success":
				if err != nil || rt.snapshot()["acpSessionId"] != "native-old" {
					t.Fatalf("lost session ID from successful load: %v", err)
				}
			case tc.name == "auth":
				if err != nil || rt.snapshot()["state"] != "auth_required" {
					t.Fatalf("login should still be available: %v", err)
				}
			case err == nil:
				t.Fatal("unknown load failure became a success")
			}
			events, err := m.h.store.ListEvents(ctx, "tenant", a.ID, s.ID, 0, 100)
			if err != nil {
				t.Fatal(err)
			}
			warnings, notices := 0, 0
			for _, e := range events {
				if !strings.Contains(string(e.Payload), acpHistoryLostNotice) {
					continue
				}
				switch e.Type {
				case "run_log":
					warnings++
				case "bot_message":
					notices++
				}
			}
			if warnings != int(created.Load()) || notices != warnings {
				t.Fatalf("history warnings=%d, notices=%d, replacements=%d", warnings, notices, created.Load())
			}
		})
	}
}

func TestACPModeUsesDeclaredOptionAndOnlyFallsBackOnRejection(t *testing.T) {
	for _, tc := range []struct {
		name     string
		code     int
		fallback int32
	}{{"accepted", 0, 0}, {"unsupported", -32601, 1}, {"unknown", -32603, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			var calls, fallback atomic.Int32
			fake := &fakeACPAdapter{onRPC: func(_ string, rpc map[string]any, send func(any)) bool {
				reply := map[string]any{"id": rpc["id"], "jsonrpc": "2.0", "result": map[string]any{}}
				params, _ := rpc["params"].(map[string]any)
				switch rpc["method"] {
				case "session/new":
					reply["result"] = map[string]any{"sessionId": "open", "configOptions": []any{map[string]any{"id": "agent_mode", "category": "mode", "type": "select", "currentValue": "build", "options": []any{map[string]any{"name": "Plan", "value": "plan"}}}}}
				case "session/set_config_option":
					if params["configId"] != "agent_mode" || params["value"] != "plan" {
						t.Error("incorrect mode option")
					}
					calls.Add(1)
					if tc.code != 0 {
						delete(reply, "result")
						reply["error"] = map[string]any{"code": tc.code, "message": "mode failure"}
					}
				case "session/set_mode":
					fallback.Add(1)
				default:
					return false
				}
				send(reply)
				return true
			}}
			m, a, s := acpAuthHarness(t, fake)
			rt := ensureSupervisorRuntime(t, m, a, s)
			err := rt.patch(context.Background(), map[string]any{"modeId": "plan"})
			if (err != nil) != (tc.code == -32603) || calls.Load() != 1 || fallback.Load() != tc.fallback || rt.isClosed() != (tc.code == -32603) {
				t.Fatalf("err=%v calls=%d fallback=%d", err, calls.Load(), fallback.Load())
			}
		})
	}
}

func TestACPConfigurationRejectionVersusUnknown(t *testing.T) {
	for _, tc := range []struct {
		name  string
		code  int
		close bool
	}{{"rejected", -32602, false}, {"uncertain", -32603, true}} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeACPAdapter{onRPC: func(_ string, rpc map[string]any, send func(any)) bool {
				if rpc["method"] != "session/set_config_option" {
					return false
				}
				send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "error": map[string]any{"code": tc.code, "message": "configuration failed"}})
				return true
			}}
			m, a, s := acpAuthHarness(t, fake)
			rt := ensureSupervisorRuntime(t, m, a, s)
			if err := rt.patch(context.Background(), map[string]any{"configId": "test", "value": "test"}); err == nil || rt.isClosed() != tc.close {
				t.Fatalf("configuration error=%v closed=%v", err, rt.isClosed())
			}
		})
	}
}
