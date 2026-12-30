// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

func mcpFormInputRequired(state string) map[string]any {
	return map[string]any{"resultType": "input_required", "requestState": state, "inputRequests": map[string]any{
		"ask": map[string]any{"method": "elicitation/create", "params": map[string]any{"message": "Which branch?", "requestedSchema": map[string]any{"type": "object", "properties": map[string]any{"branch": map[string]any{"type": "string"}}}}},
	}}
}

func waitSessionEvent(t *testing.T, h *handler, agent, session, typ string) Event {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		events, _ := h.store.ListEvents(context.Background(), "tenant", agent, session, 0, 500)
		for _, e := range events {
			if e.Type == typ {
				return e
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no %s event", typ)
	return Event{}
}

// --- 1. ACP callers --------------------------------------------------------

func TestMCPInputForACPCallerIsAskedInTheACPConversation(t *testing.T) {
	for _, withTurn := range []bool{false, true} {
		name := "run-less"
		if withTurn {
			name = "current turn"
		}
		t.Run(name, func(t *testing.T) {
			x := newACPCallerHarness(t)
			var runID string
			if withTurn {
				run, err := x.h.store.StartRun(context.Background(), "tenant", x.rt.agentID, x.rt.sid, "go", nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				runID = run.ID
				x.rt.mu.Lock()
				x.rt.currentRunID = runID
				x.rt.mu.Unlock()
			}
			up := newMCPFakeUpstream(t, func(n int, req mcpTestRequest, w http.ResponseWriter) any {
				if n == 1 {
					return mcpFormInputRequired("acp-1")
				}
				return map[string]any{"resultType": "complete", "content": []any{map[string]any{"type": "text", "text": "done"}}}
			})
			done := make(chan error, 1)
			go func() {
				_, err := x.h.mcpRPC(x.ctx, mcpTestInstance(up.URL), "tools/call", map[string]any{"name": "branch"})
				done <- err
			}()
			ev := waitSessionEvent(t, x.h, x.rt.agentID, x.rt.sid, "elicitation_request")
			payload := map[string]any{}
			_ = json.Unmarshal(ev.Payload, &payload)
			if payload["source"] != "mcp" || payload["mode"] != "form" || payload["toolCallId"] != nil {
				t.Fatalf("ACP elicitation payload: %#v", payload)
			}
			if withTurn && (ev.RunID == nil || *ev.RunID != runID) || !withTurn && ev.RunID != nil {
				t.Fatalf("run attachment: %v (turn %q)", ev.RunID, runID)
			}
			if err := x.h.resolveMCPElicitation(context.Background(), "tenant", x.rt.agentID, x.rt.sid, payload["requestId"].(string), "accept", map[string]any{"branch": "main"}); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			reqs := up.snapshot()
			elicitation, _ := mcpClientCaps(reqs[0])["elicitation"].(map[string]any)
			retry := reqs[1].Params["inputResponses"].(map[string]any)["ask"].(map[string]any)
			if elicitation["form"] == nil || retry["action"] != "accept" || reqs[1].Params["requestState"] != "acp-1" {
				t.Fatalf("ACP caller request/retry: caps=%#v retry=%#v", mcpClientCaps(reqs[0]), reqs[1].Params)
			}
		})
	}
}

func TestMCPInputForACPCallerFailsClosedWhenRuntimeCloses(t *testing.T) {
	x := newACPCallerHarness(t)
	up := newMCPFakeUpstream(t, func(int, mcpTestRequest, http.ResponseWriter) any { return mcpFormInputRequired("acp-2") })
	done := make(chan error, 1)
	go func() {
		_, err := x.h.mcpRPC(x.ctx, mcpTestInstance(up.URL), "tools/call", map[string]any{"name": "branch"})
		done <- err
	}()
	waitSessionEvent(t, x.h, x.rt.agentID, x.rt.sid, "elicitation_request")
	close(x.rt.done)
	select {
	case err := <-done:
		if !errors.Is(err, errMCPElicitationClosed) {
			t.Fatalf("runtime close: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("elicitation outlived the ACP runtime")
	}
	resolved := waitSessionEvent(t, x.h, x.rt.agentID, x.rt.sid, "elicitation_resolved")
	if !strings.Contains(string(resolved.Payload), `"reason":"closed"`) {
		t.Fatalf("resolved: %s", resolved.Payload)
	}
	if len(up.snapshot()) != 1 {
		t.Fatal("upstream retried after the conversation closed")
	}
	// Closed runtimes declare no elicitation.
	if form, _ := (&mcpACPBroker{h: x.h, c: x.ctx.Value(acpMCPCallerKey{}).(acpMCPCaller)}).elicitModes(context.Background()); form {
		t.Fatal("closed ACP runtime still offers elicitation")
	}
}

// --- 2. MRTR pass-through for modern downstream clients -------------------

func mcpPassthroughGateway(t *testing.T, handle func(n int, req mcpTestRequest, w http.ResponseWriter) any) (*handler, httpx.Principal, string, *mcpFakeUpstream) {
	t.Helper()
	up := newMCPFakeUpstream(t, func(n int, req mcpTestRequest, w http.ResponseWriter) any {
		if req.Method == "tools/list" {
			return map[string]any{"tools": []any{map[string]any{"name": "deploy", "inputSchema": map[string]any{"type": "object"}}}}
		}
		return handle(n, req, w)
	})
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	store := NewStore(d)
	space, _ := store.CreateSpace(context.Background(), "tenant", Space{Name: "S", WorkspaceKind: "local"})
	config, _ := json.Marshal(map[string]any{"url": up.URL, "exposure": "direct"})
	now := d.Clock()
	if _, err := d.DB.Exec(`INSERT INTO component_instances(id,tenant_id,component_type,component_ref,name,config_json,secret_json,status,created_at,updated_at) VALUES('inst-p','tenant','mcp','ops','ops',?,'{}','ready',?,?)`, string(config), now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := d.DB.Exec(`INSERT INTO agent_bindings(id,tenant_id,space_id,agent_id,instance_id,created_at) VALUES(?,?,?,NULL,'inst-p',?)`, d.NewID(), "tenant", space.ID, now); err != nil {
		t.Fatal(err)
	}
	h := &handler{deps: d, store: store}
	h.service = NewService(store)
	h.hub = newRunnerHub(d)
	return h, httpx.Principal{TenantID: "tenant", UserID: "user-a", Role: "owner", SpaceID: space.ID}, mcpToolModelName("ops", "ops", "deploy"), up
}

func mcpGatewayCall(h *handler, p httpx.Principal, id int, tool string, args map[string]any, extra map[string]any, caps map[string]any) map[string]any {
	params := map[string]any{"name": tool, "arguments": args}
	for k, v := range extra {
		params[k] = v
	}
	body := map[string]any{"jsonrpc": "2.0", "id": id, "method": "tools/call", "params": mcpModernParams(params, mcpProtocolVersion, caps)}
	rec := mcpGatewayDo(h, p, body, mcpModernHeaders("tools/call", tool))
	out := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out
}

var mcpFormCaps = map[string]any{"elicitation": map[string]any{}}

func TestMCPPassthroughRoundTripForModernClients(t *testing.T) {
	var upstreamRetry atomic.Value
	h, p, tool, up := mcpPassthroughGateway(t, func(n int, req mcpTestRequest, w http.ResponseWriter) any {
		if req.Params["inputResponses"] == nil {
			return mcpFormInputRequired("upstream-secret-state")
		}
		upstreamRetry.Store(req.Params)
		return map[string]any{"resultType": "complete", "content": []any{map[string]any{"type": "text", "text": "deployed"}}}
	})
	args := map[string]any{"env": "prod"}
	first := mcpGatewayCall(h, p, 1, tool, args, nil, mcpFormCaps)
	result, _ := first["result"].(map[string]any)
	state, _ := result["requestState"].(string)
	requests, _ := result["inputRequests"].(map[string]any)
	if result["resultType"] != "input_required" || requests["ask"] == nil || !strings.HasPrefix(state, mcpPassthroughStatePrefix) || result["cacheScope"] != nil {
		t.Fatalf("pass-through result: %#v", first)
	}
	answer := map[string]any{"inputResponses": map[string]any{"ask": map[string]any{"action": "accept", "content": map[string]any{"branch": "main"}}}, "requestState": state}

	tampered := map[string]any{"inputResponses": answer["inputResponses"], "requestState": state[:len(state)-2] + "xx"}
	if out := mcpGatewayCall(h, p, 2, tool, args, tampered, mcpFormCaps); out["error"] == nil {
		t.Fatalf("tampered requestState accepted: %#v", out)
	}
	other := p
	other.UserID = "user-b"
	if out := mcpGatewayCall(h, other, 3, tool, args, answer, mcpFormCaps); out["error"] == nil {
		t.Fatalf("requestState replayed by another principal: %#v", out)
	}
	if out := mcpGatewayCall(h, p, 4, tool, map[string]any{"env": "staging"}, answer, mcpFormCaps); !strings.Contains(string(raw(out)), mcpCodeInputInvalid) {
		t.Fatalf("requestState reused with other arguments: %#v", out)
	}
	if upstreamRetry.Load() != nil {
		t.Fatal("a rejected retry reached the upstream")
	}

	final := mcpGatewayCall(h, p, 5, tool, args, answer, mcpFormCaps)
	if !strings.Contains(string(raw(final["result"])), "deployed") {
		t.Fatalf("retry result: %#v", final)
	}
	forwarded := upstreamRetry.Load().(map[string]any)
	ask := forwarded["inputResponses"].(map[string]any)["ask"].(map[string]any)
	if forwarded["requestState"] != "upstream-secret-state" || ask["action"] != "accept" {
		t.Fatalf("upstream retry: %#v", forwarded)
	}
	calls := 0
	for _, req := range up.snapshot() {
		if req.Method == "tools/call" {
			calls++
		}
	}
	if calls != 2 {
		t.Fatalf("upstream tools/call count: %d", calls)
	}
}

func TestMCPPassthroughRequiresDeclaredCapabilities(t *testing.T) {
	h, p, tool, _ := mcpPassthroughGateway(t, func(int, mcpTestRequest, http.ResponseWriter) any { return mcpFormInputRequired("s") })
	out := mcpGatewayCall(h, p, 1, tool, map[string]any{}, nil, map[string]any{})
	if !strings.Contains(string(raw(out)), mcpCodeInputUnavailable) {
		t.Fatalf("client without elicitation: %#v", out)
	}
}

func TestMCPPassthroughRoundCapAndDeadline(t *testing.T) {
	h, p, tool, up := mcpPassthroughGateway(t, func(n int, req mcpTestRequest, w http.ResponseWriter) any {
		return mcpFormInputRequired("again")
	})
	args := map[string]any{}
	extra := map[string]any(nil)
	for round := 1; ; round++ {
		out := mcpGatewayCall(h, p, round, tool, args, extra, mcpFormCaps)
		result, _ := out["result"].(map[string]any)
		if result == nil {
			if !strings.Contains(string(raw(out)), mcpCodeInputRoundLimit) || round != mcpMaxInputRounds+1 {
				t.Fatalf("round %d: %#v", round, out)
			}
			break
		}
		extra = map[string]any{"inputResponses": map[string]any{"ask": map[string]any{"action": "decline"}}, "requestState": result["requestState"]}
	}
	if n := len(up.snapshot()); n < mcpMaxInputRounds+1 {
		t.Fatalf("upstream calls: %d", n)
	}

	// An expired envelope is rejected without reaching the upstream.
	pass := &mcpPassthrough{secret: h.deps.Secret, binding: mcpPassthroughBinding{Tenant: "tenant", User: "user-a", Space: p.SpaceID}}
	expired := pass.encode(mcpPassthroughState{Version: 1, Binding: pass.binding, Instance: "inst-p", Method: "tools/call", Name: "deploy", ArgsHash: mcpArgsHash(map[string]any{"arguments": map[string]any{}}), Round: 1, Deadline: time.Now().Add(-time.Second).UnixMilli()})
	before := len(up.snapshot())
	out := mcpGatewayCall(h, p, 99, tool, args, map[string]any{"inputResponses": map[string]any{}, "requestState": expired}, mcpFormCaps)
	if out["error"] == nil || len(up.snapshot()) != before {
		t.Fatalf("expired requestState: %#v", out)
	}
}

// --- 3. MCP Apps CSP ------------------------------------------------------

func TestMCPAppCSPExcludesZakuraOrigins(t *testing.T) {
	csp := mcpAppCSP(map[string]any{
		"connectDomains":  []any{"https://app.zakura.example", "https://*.zakura.example", "wss://api.zakura.example", "https://api.example.com"},
		"frameDomains":    []any{"https://app.zakura.example:443", "https://player.example.com"},
		"resourceDomains": []any{"https://cdn.example.com"},
	}, "app.zakura.example", "api.zakura.example")
	if got := csp["connectDomains"].([]string); len(got) != 1 || got[0] != "https://api.example.com" {
		t.Fatalf("connect: %v", got)
	}
	if got := csp["frameDomains"].([]string); len(got) != 1 || got[0] != "https://player.example.com" {
		t.Fatalf("frame: %v", got)
	}
	if !mcpCSPCoversHost("https://*.zakura.example", []string{"zakura.example"}) || mcpCSPCoversHost("https://zakura.example.evil.com", []string{"zakura.example"}) {
		t.Fatal("wildcard matching")
	}
	h := mcpTestHandler(t)
	h.deps.PublicURL, h.deps.WebURL = "https://api.zakura.example", "https://app.zakura.example:8443"
	if hosts := h.mcpZakuraHosts(); len(hosts) != 2 || hosts[1] != "app.zakura.example:8443" {
		t.Fatalf("zakura hosts: %v", hosts)
	}
}
