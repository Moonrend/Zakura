// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

func TestACPRunnerReachableBaseURLDevLoopback(t *testing.T) {
	for _, tc := range []struct {
		url       string
		container bool
		dev       bool
		want      string // "" means rejected
	}{
		{"http://localhost:8787", true, true, "http://host.docker.internal:8787/mcp"},
		{"http://127.0.0.1:8787", true, true, "http://host.docker.internal:8787/mcp"},
		{"http://localhost:8787", false, true, "http://localhost:8787/mcp"},
		{"http://localhost:8787", true, false, ""},
		{"http://localhost:8787", false, false, "http://localhost:8787/mcp"},
		{"http://zakura.example:8787", true, true, ""},
		{"http://zakura.example", false, true, ""},
		{"https://zakura.example", true, false, "https://zakura.example/mcp"},
		{"https://localhost:8787", true, false, "https://host.docker.internal:8787/mcp"},
		{"", true, true, ""},
	} {
		got, err := acpMCPGatewayURL(tc.url, tc.container, tc.dev)
		if tc.want == "" {
			var unreachable acpMCPUnreachable
			if err == nil || !errors.As(err, &unreachable) || unreachable.warning != acpMCPPublicURLWarning {
				t.Errorf("%s container=%v dev=%v: accepted %q (%v)", tc.url, tc.container, tc.dev, got, err)
			}
			if route := acpZakuraGatewayBaseURL(tc.url, tc.container, tc.dev); route != "" {
				t.Errorf("%s: model route accepted %q where MCP is rejected", tc.url, route)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("%s container=%v dev=%v: got %q %v, want %q", tc.url, tc.container, tc.dev, got, err, tc.want)
		}
		if route := acpZakuraGatewayBaseURL(tc.url, tc.container, tc.dev); route != strings.TrimSuffix(tc.want, "/mcp")+"/v1" {
			t.Errorf("%s: model route %q disagrees with MCP gateway %q", tc.url, route, tc.want)
		}
	}
}

func TestACPMCPUnreachableGatewayDegradesInsteadOfFailing(t *testing.T) {
	h, rt, _ := acpMCPFixture(t)
	rt.adapterImage = "ghcr.io/moonrend/acp-registry/codex-acp:2.18.0" // containerized
	for _, tc := range []struct {
		name, url, platform string
		dev                 bool
		warning             string
	}{
		{"production http", "http://zakura.example", "darwin", false, acpMCPPublicURLWarning},
		{"missing", "", "darwin", false, acpMCPPublicURLWarning},
		{"dev loopback on linux", "http://localhost:8787", "linux", true, acpMCPLinuxDevWarning},
		{"dev loopback on macOS", "http://localhost:8787", "darwin", true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := h.deps.DB.Exec(`DELETE FROM runtime_nodes WHERE id='node'`); err != nil {
				t.Fatal(err)
			}
			info, _ := json.Marshal(map[string]any{"platform": tc.platform})
			if _, err := h.deps.DB.Exec(`INSERT INTO runtime_nodes(id,tenant_id,name,slug,kind,status,token_hash,capabilities_json,host_info_json,storage_root,labels_json,is_shared,created_at,updated_at) VALUES('node','tenant','Runner','runner','computer','online','x','{}',?,'/srv/zakura','{}',false,'now','now')`, string(info)); err != nil {
				t.Fatal(err)
			}
			rt.runner = &runnerSession{nodeID: "node"}
			h.deps.PublicURL, h.deps.DevHTTP = tc.url, tc.dev
			servers, err := rt.mcpSessionServers(context.Background())
			if err != nil {
				t.Fatalf("MCP misconfiguration failed the Agent start: %v", err)
			}
			if tc.warning != "" {
				if len(servers) != 0 || rt.mcpWarning != tc.warning || rt.mcpGrantHash != "" {
					t.Fatalf("servers=%#v warning=%q grant=%q", servers, rt.mcpWarning, rt.mcpGrantHash)
				}
				return
			}
			if len(servers) != 1 || rt.mcpWarning != "" || rt.mcpGrantHash == "" {
				t.Fatalf("dev loopback on macOS must attach MCP: %#v %q", servers, rt.mcpWarning)
			}
			desc, _ := servers[0].(map[string]any)
			if desc["url"] != "http://host.docker.internal:8787/mcp" {
				t.Fatalf("descriptor %#v", desc)
			}
			rt.revokeMCPGrant()
		})
	}
	// A security failure still blocks the session, now with a stable code.
	h.deps.PublicURL, h.deps.DevHTTP = "https://zakura.example", false
	rt.mcpActor = &httpx.Principal{TenantID: "tenant", UserID: "acp-user", OAuth: true}
	_, err := rt.mcpSessionServers(context.Background())
	if class := acpStartFailure(err); err == nil || class.code != acpCodeMCPUnavailable {
		t.Fatalf("OAuth actor: %v %#v", err, class)
	}
}

func TestACPStartWithoutZakuraToolsWarnsOnce(t *testing.T) {
	fake := &fakeACPAdapter{}
	manager, agent, session := acpAuthHarness(t, fake)
	h := manager.h
	h.acp = manager
	h.mcpSessions = map[string]spaceMCPSession{}
	h.deps.PublicURL = ""
	insertMCPInstance(t, h.deps, "warn-inst", "tenant", nil, "demo", "Demo", map[string]any{"url": "https://mcp.example"})
	insertMCPBinding(t, h.deps, "warn-bind", "tenant", agent.SpaceID, "warn-inst")
	ctx := httpx.WithPrincipal(context.Background(), acpMCPUser(t, h))
	countWarnings := func() int {
		events, err := h.store.ListEvents(context.Background(), "tenant", agent.ID, session.ID, 0, 500)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, e := range events {
			if e.Type == "run_log" && strings.Contains(string(e.Payload), acpCodeMCPUnavailable) && strings.Contains(string(e.Payload), "acp-notice") {
				n++
			}
		}
		return n
	}
	for attempt := 0; attempt < 2; attempt++ {
		rt, err := manager.ensure(ctx, "tenant", agent.ID, session.ID)
		if err != nil {
			t.Fatalf("attempt %d: Agent start failed: %v", attempt, err)
		}
		snap := rt.snapshot()
		if snap["state"] != "idle" || snap["mcpAttached"] != false || snap["mcpWarning"] != acpMCPPublicURLWarning || snap["mcpWarningCode"] != acpCodeMCPUnavailable {
			t.Fatalf("attempt %d snapshot: %#v", attempt, snap)
		}
		if got := countWarnings(); got != 1 {
			t.Fatalf("attempt %d: %d warnings, want exactly one", attempt, got)
		}
		_ = rt.close(errors.New("tenant runtime stopped"))
		manager.mu.Lock()
		delete(manager.runtimes, session.ID)
		manager.mu.Unlock()
	}
}

func TestACPStartErrorWorkspaceTrust(t *testing.T) {
	fake := &fakeACPAdapter{onRPC: func(_ string, rpc map[string]any, send func(any)) bool {
		if rpc["method"] != "session/new" {
			return false
		}
		send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "error": map[string]any{"code": -32600, "message": "Invalid request: Workspace Trust Required: private-detail"}})
		return true
	}}
	manager, agent, session := acpAuthHarness(t, fake)
	_, err := manager.ensure(context.Background(), "tenant", agent.ID, session.ID)
	if acpStartFailure(err).code != acpCodeWorkspaceTrust || strings.Contains(err.Error(), "private-detail") {
		t.Fatalf("expected a sanitized trust failure, got %v", err)
	}
}

func TestACPStartErrorClassification(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
	}{
		{ErrNotFound, acpCodeProfileNotFound},
		{errACPProfileDisabled, acpCodeDisabled},
		{acpProfileInvalidError{"ACP profile requires API key"}, acpCodeProfileInvalid},
		{acpStartStoppedError{acpImageError{errors.New("manifest unknown")}}, acpCodeImageNotReady},
		{acpStartStoppedError{acpImageError{errors.New("runtime node agent is offline")}}, acpAuthCodeNodeOffline},
		{errors.New("ACP adapter exited"), acpCodeStartFailed},
		{&acpRPCError{Code: -32000, Message: "Authentication required"}, acpCodeLoginRequired},
		{acpStartStoppedError{errACPWorkspaceTrust}, acpCodeWorkspaceTrust},
		{errACPCredentialBusy, acpCodeBusy},
		{acpMCPUnavailableError{errors.New("actor changed")}, acpCodeMCPUnavailable},
		{errors.New("runtime node returned no ACP process id"), acpCodeStartFailed},
		{acpStartStoppedError{errors.New(`workspace subpath "site" is not a real directory`)}, acpCodeProjectMount},
	} {
		class := acpStartFailure(tc.err)
		if class.code != tc.code || class.message == "" || class.status < 400 {
			t.Errorf("%v: %#v, want %s", tc.err, class, tc.code)
		}
	}
	if !errors.Is(errACPProfileDisabled, ErrNotFound) {
		t.Fatal("a disabled profile must still read as not found to existing callers")
	}
	if _, coded := classifyACPStartError(errors.New("ACP prompt interrupted")); coded {
		t.Fatal("a later runtime error must keep its plain text")
	}
}

func TestACPOfflineDraftStartAndReconnect(t *testing.T) {
	rig := newLoginSessionRig(t, &fakeACPAdapter{})
	h := rig.h
	runner, err := h.hub.get("node")
	if err != nil {
		t.Fatal(err)
	}
	runner.close(errors.New("runner disconnected"))
	router := chi.NewRouter()
	h.registerACP(router)
	base := "/agents/" + rig.key.agent
	for _, path := range []string{base + "/acp/draft", base + "/sessions/" + rig.key.sid + "/acp-runtime/reconnect"} {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"profileId":"codex","requestId":"offline"}`))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r.WithContext(httpx.WithPrincipal(r.Context(), rig.actor)))
		var body map[string]any
		if w.Code != 503 || json.Unmarshal(w.Body.Bytes(), &body) != nil || body["code"] != "node_offline" {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	ctx := context.Background()
	if draft, err := h.findACPDraft(ctx, "tenant", rig.actor.UserID, rig.key.agent, "codex", "offline"); err != nil || draft != nil {
		t.Fatalf("offline draft was created: %v %v", draft, err)
	}
	if _, err := h.acp.ensure(ctx, "tenant", rig.key.agent, rig.key.sid); !acpAuthNodeOffline(err) {
		t.Fatalf("background start: %v", err)
	}
	if state, err := h.acp.snapshot(ctx, "tenant", rig.key.agent, rig.key.sid); err != nil || state["code"] != "node_offline" || state["state"] != "error" {
		t.Fatalf("background failure lost: %#v %v", state, err)
	}
}

func TestACPDraftCodedErrorsAndIdempotentRetry(t *testing.T) {
	manager, agent, _ := acpAuthHarness(t, &fakeACPAdapter{})
	h := manager.h
	h.acp = manager
	t.Cleanup(manager.closeAll) // drafts start adapters: stop them before the fake runner closes
	actor := acpMCPUser(t, h)
	post := func(body map[string]any) (int, map[string]any) {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/api/agents/"+agent.ID+"/acp/draft", bytes.NewReader(raw))
		route := chi.NewRouteContext()
		route.URLParams.Add("id", agent.ID)
		req = req.WithContext(context.WithValue(httpx.WithPrincipal(req.Context(), actor), chi.RouteCtxKey, route))
		w := httptest.NewRecorder()
		h.acpDraft(w, req)
		out := map[string]any{}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	for _, tc := range []struct {
		body   map[string]any
		status int
		code   string
	}{
		{map[string]any{}, 400, acpCodeBadRequest},
		{map[string]any{"profileId": "codex", "requestId": strings.Repeat("x", 65)}, 400, acpCodeBadRequest},
		{map[string]any{"profileId": "missing"}, 404, acpCodeProfileNotFound},
	} {
		if status, out := post(tc.body); status != tc.status || out["code"] != tc.code || out["error"] == "" {
			t.Fatalf("%v: %d %#v", tc.body, status, out)
		}
	}
	if err := h.saveSpaceACP(context.Background(), "tenant", agent.SpaceID, map[string]any{"agents": map[string]any{"codex": map[string]any{"enabled": false, "command": "fake-adapter"}}}); err != nil {
		t.Fatal(err)
	}
	if status, out := post(map[string]any{"profileId": "codex"}); status != http.StatusConflict || out["code"] != acpCodeDisabled {
		t.Fatalf("disabled profile: %d %#v", status, out)
	}
	if err := h.saveSpaceACP(context.Background(), "tenant", agent.SpaceID, map[string]any{"agents": map[string]any{"codex": map[string]any{"enabled": true, "command": "fake-adapter"}}}); err != nil {
		t.Fatal(err)
	}

	status, first := post(map[string]any{"profileId": "codex", "requestId": "req-1"})
	if status != http.StatusCreated {
		t.Fatalf("draft: %d %#v", status, first)
	}
	status, again := post(map[string]any{"profileId": "codex", "requestId": "req-1"})
	id := func(out map[string]any) any { return out["session"].(map[string]any)["id"] }
	if status != http.StatusCreated || id(again) != id(first) || again["replayed"] != true {
		t.Fatalf("retry created a duplicate: %#v %#v", first, again)
	}
	if _, other := post(map[string]any{"profileId": "codex", "requestId": "req-2"}); id(other) == id(first) {
		t.Fatal("a different requestId reused the draft")
	}
	if _, plain := post(map[string]any{"profileId": "codex"}); id(plain) == id(first) {
		t.Fatal("a request without requestId reused the draft")
	}

}
