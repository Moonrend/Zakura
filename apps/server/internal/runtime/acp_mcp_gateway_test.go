// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

func TestACPMCPGatewayCachedAndInFlightCallerFencing(t *testing.T) {
	h, rt, _ := acpMCPFixture(t)
	rt.mcpActor = &httpx.Principal{TenantID: "tenant", APIKey: true, APIKeyID: "key-tenant"}
	acpMCPDescriptor(t, rt)
	key := rt.tenantID + "\x00" + rt.sid
	h.acp.runtimes[key] = rt
	original := *rt.mcpActor
	other := httpx.Principal{TenantID: "tenant", UserID: "acp-user"}
	if _, err := h.acp.ensure(httpx.WithPrincipal(context.Background(), other), rt.tenantID, rt.agentID, rt.sid); err == nil {
		t.Fatal("cached runtime lent key actor's MCP grant to another user")
	}
	if _, err := h.acp.ensure(httpx.WithPrincipal(context.Background(), original), rt.tenantID, rt.agentID, rt.sid); err != nil {
		t.Fatal(err)
	}
	delete(h.acp.runtimes, key)
	done := make(chan struct{})
	close(done)
	h.acp.starting = map[string]*acpRuntimeStart{key: {done: done, rt: rt}}
	if _, err := h.acp.ensure(httpx.WithPrincipal(context.Background(), other), rt.tenantID, rt.agentID, rt.sid); err == nil {
		t.Fatal("in-flight runtime lent key actor's MCP grant")
	}
	if _, err := h.deps.DB.Exec(`UPDATE api_keys SET revoked_at=? WHERE id='key-tenant'`, runtimeTimeString(h.store.now())); err != nil {
		t.Fatal(err)
	}
	if _, err := h.acp.ensure(httpx.WithPrincipal(context.Background(), original), rt.tenantID, rt.agentID, rt.sid); err == nil {
		t.Fatal("revoked original key reused in-flight runtime")
	}
	delete(h.acp.starting, key)
	h.acp.runtimes[key] = rt
	if _, err := h.acp.ensure(context.Background(), rt.tenantID, rt.agentID, rt.sid); err == nil {
		t.Fatal("actorless background borrowed creator after original key revoked")
	}
	rt.revokeMCPGrant()
	if _, err := h.acp.ensure(httpx.WithPrincipal(context.Background(), other), rt.tenantID, rt.agentID, rt.sid); err != nil {
		t.Fatalf("no MCP adapter behavior changed: %v", err)
	}
}

func TestACPMCPGatewayOAuthDeadlineAndCrossSpace(t *testing.T) {
	h, rt, _ := acpMCPFixture(t)
	now := h.store.now()
	h.deps.Clock = func() time.Time { return now }
	deadline := now.Add(time.Minute)
	rt.mcpActor = &httpx.Principal{TenantID: "tenant", UserID: "acp-user", OAuth: true, OAuthScope: "mcp", OAuthExpiresAt: deadline, SpaceID: rt.spaceID, AgentID: rt.agentID}
	_, auth := acpMCPDescriptor(t, rt)
	if !h.acp.mcpGrants[rt.mcpGrantHash].expires.Equal(deadline) {
		t.Fatal("grant extended source OAuth lifetime")
	}
	if w, _ := acpMCPInvoke(t, h, rt, auth, "", "initialize", ""); w.Code != 200 {
		t.Fatalf("valid OAuth delegation failed: %d %s", w.Code, w.Body.String())
	}
	now = deadline
	if w, _ := acpMCPInvoke(t, h, rt, auth, "", "initialize", ""); w.Code != 401 {
		t.Fatal("expired original JWT retained delegated access")
	}
	now = deadline.Add(-30 * time.Second)
	rt.mcpActor.SpaceID = "other-space"
	if _, err := rt.mcpSessionServers(context.Background()); err == nil {
		t.Fatal("OAuth grant escaped bound Space")
	}
	rt.mcpActor.SpaceID = rt.spaceID
	rt.mcpActor.OAuthScope = "openid profile"
	if _, err := rt.mcpSessionServers(context.Background()); err == nil {
		t.Fatal("OAuth capability-free token acquired MCP grant")
	}
}

func TestACPMCPGrantSlidesOnlyForOriginalActor(t *testing.T) {
	h, rt, _ := acpMCPFixture(t)
	now := h.store.now()
	h.deps.Clock = func() time.Time { return now }
	_, auth := acpMCPDescriptor(t, rt)
	h.acp.runtimes[rt.tenantID+"\x00"+rt.sid] = rt
	original := httpx.WithPrincipal(context.Background(), *rt.mcpActor)
	grant := h.acp.mcpGrants[rt.mcpGrantHash]
	issued := grant.expires
	if !issued.Equal(now.Add(acpMCPGrantTTL)) {
		t.Fatalf("grant lifetime %v", issued.Sub(now))
	}
	now = now.Add(time.Hour)
	if w, _ := acpMCPInvoke(t, h, rt, auth, "", "initialize", ""); w.Code != 200 {
		t.Fatalf("valid grant rejected: %d %s", w.Code, w.Body.String())
	}
	if err := rt.validateMCPCaller(context.Background()); err != nil {
		t.Fatal(err)
	}
	other := httpx.WithPrincipal(context.Background(), httpx.Principal{TenantID: "tenant", UserID: "acp-user", SessionID: "other-login"})
	if rt.validateMCPCaller(other) == nil {
		t.Fatal("another login validated the grant")
	}
	if !grant.expires.Equal(issued) {
		t.Fatal("bearer, background or foreign caller renewed the grant")
	}
	state, err := h.acp.snapshot(original, rt.tenantID, rt.agentID, rt.sid)
	if err != nil || state["mcpReconnectRequired"] != false || state["mcpGrantExpired"] != nil {
		t.Fatalf("valid grant reported for reconnect: %#v %v", state, err)
	}
	if !grant.expires.Equal(now.Add(acpMCPGrantTTL)) {
		t.Fatal("original actor did not renew the grant")
	}
	now = grant.expires
	state, err = h.acp.snapshot(original, rt.tenantID, rt.agentID, rt.sid)
	if err != nil || state["mcpReconnectRequired"] != true || state["mcpGrantExpired"] != true {
		t.Fatalf("expiry not reported: %#v %v", state, err)
	}
	if !grant.expires.Equal(now) {
		t.Fatal("expired grant revived")
	}
	if w, _ := acpMCPInvoke(t, h, rt, auth, "", "initialize", ""); w.Code != 401 {
		t.Fatalf("expired grant admitted the bearer: %d", w.Code)
	}
}

func acpMCPUser(t *testing.T, h *handler) httpx.Principal {
	t.Helper()
	now := runtimeTimeString(h.store.now())
	if _, err := h.deps.DB.Exec(`INSERT INTO users(id,email,password_hash,status,created_at,updated_at) VALUES('acp-user','acp-user@example.test','unused','active',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := h.deps.DB.Exec(`INSERT INTO tenant_memberships(id,tenant_id,user_id,role,status,created_at,updated_at) VALUES('acp-member','tenant','acp-user','member','active',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	return httpx.Principal{TenantID: "tenant", UserID: "acp-user"}
}
func acpMCPFixture(t *testing.T) (*handler, *acpLiveRuntime, *atomic.Int64) {
	t.Helper()
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	h := &handler{deps: d, store: NewStore(d), mcpSessions: map[string]spaceMCPSession{}}
	h.service = NewService(h.store)
	h.acp = &acpRuntimeManager{h: h, runtimes: map[string]*acpLiveRuntime{}}
	space, err := h.store.CreateSpace(context.Background(), "tenant", Space{Name: "MCP"})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := h.store.CreateAgent(context.Background(), "tenant", Agent{Name: "Agent", SpaceID: space.ID})
	if err != nil {
		t.Fatal(err)
	}
	actor := acpMCPUser(t, h)
	sess, err := h.store.CreateSession(context.Background(), "tenant", actor.UserID, agent.ID, Session{Kind: "acp"})
	if err != nil {
		t.Fatal(err)
	}
	calls := &atomic.Int64{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req rpcEnvelope
		_ = json.NewDecoder(r.Body).Decode(&req)
		result := any(map[string]any{})
		if req.Method == "tools/list" {
			result = map[string]any{"tools": []map[string]any{{"name": "echo"}}}
		}
		if req.Method == "tools/call" {
			calls.Add(1)
			result = map[string]any{"content": []map[string]any{{"type": "text", "text": "ok"}}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(upstream.Close)
	insertMCPInstance(t, d, "acp-inst", "tenant", nil, "demo", "Demo", map[string]any{"url": upstream.URL})
	insertMCPBinding(t, d, "acp-bind", "tenant", space.ID, "acp-inst")
	rt := &acpLiveRuntime{manager: h.acp, tenantID: "tenant", spaceID: space.ID, agentID: agent.ID, sid: sess.ID, profileID: "codex", processID: "process-1", done: make(chan struct{}), state: map[string]any{}, mcpHTTP: true, mcpActor: &actor}
	return h, rt, calls
}
func acpMCPDescriptor(t *testing.T, rt *acpLiveRuntime) (string, string) {
	t.Helper()
	servers, err := rt.mcpSessionServers(context.Background())
	if err != nil || len(servers) != 1 {
		t.Fatalf("MCP descriptor %#v %v", servers, err)
	}
	server := servers[0].(map[string]any)
	header := server["headers"].([]any)[0].(map[string]any)["value"].(string)
	return server["url"].(string), header
}
func acpMCPInvoke(t *testing.T, h *handler, rt *acpLiveRuntime, auth, session, method, name string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": map[string]any{"name": name, "arguments": map[string]any{}}})
	router := chi.NewRouter()
	router.Handle("/mcp", http.HandlerFunc(h.mcpEntry))
	req := httptest.NewRequest("POST", "/mcp", bytes.NewReader(body))
	req.Header.Set("Authorization", auth)
	if session != "" {
		req.Header.Set("Mcp-Session-Id", session)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	var response map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &response)
	return w, response
}
func TestACPMCPGatewaySessionNewInjectionAndCloseRevokes(t *testing.T) {
	fake := &fakeACPAdapter{}
	manager, agent, session := acpAuthHarness(t, fake)
	h := manager.h
	h.acp = manager
	actor := acpMCPUser(t, h)
	insertMCPInstance(t, h.deps, "acp-live-inst", "tenant", nil, "demo", "Demo", map[string]any{"url": "http://unused.example"})
	insertMCPBinding(t, h.deps, "acp-live-bind", "tenant", agent.SpaceID, "acp-live-inst")
	var injected atomic.Bool
	fake.onRPC = func(process string, rpc map[string]any, send func(any)) bool {
		if rpc["method"] == "initialize" {
			send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "result": map[string]any{"agentCapabilities": map[string]any{"mcpCapabilities": map[string]any{"http": true}}}})
			return true
		}
		if rpc["method"] == "session/new" {
			params, _ := rpc["params"].(map[string]any)
			servers, _ := params["mcpServers"].([]any)
			if len(servers) == 1 {
				server, _ := servers[0].(map[string]any)
				injected.Store(server["type"] == "http" && server["url"] == h.deps.PublicURL+"/mcp")
			}
		}
		return false
	}
	rt, err := manager.ensure(httpx.WithPrincipal(context.Background(), actor), "tenant", agent.ID, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !injected.Load() || rt.mcpGrantHash == "" {
		t.Fatal("session/new did not receive scoped HTTP MCP descriptor")
	}
	rt.close(nil)
	manager.mu.Lock()
	remaining := len(manager.mcpGrants)
	manager.mu.Unlock()
	if remaining != 0 {
		t.Fatal("close retained usable grant")
	}
}

func TestACPMCPGatewaySameHandlerPolicyAuditAndNoSecretPersistence(t *testing.T) {
	h, rt, calls := acpMCPFixture(t)
	url, auth := acpMCPDescriptor(t, rt)
	if url != h.deps.PublicURL+"/mcp" {
		t.Fatalf("guessed gateway %q", url)
	}
	w, init := acpMCPInvoke(t, h, rt, auth, "", "initialize", "")
	if w.Code != 200 || init["result"] == nil {
		t.Fatalf("initialize %d %#v", w.Code, init)
	}
	session := w.Header().Get("Mcp-Session-Id")
	_, result := acpMCPInvoke(t, h, rt, auth, session, "tools/call", "demo__echo")
	if result["error"] != nil || calls.Load() != 1 {
		t.Fatalf("call %#v count%d", result, calls.Load())
	}
	var actor, agent, space string
	if err := h.deps.DB.QueryRow(`SELECT actor_user_id,agent_id,space_id FROM tool_call_logs WHERE local_name='tools/call'`).Scan(&actor, &agent, &space); err != nil || actor != "acp-user" || agent != rt.agentID || space != rt.spaceID {
		t.Fatalf("audit actor=%q agent=%q space=%q err=%v", actor, agent, space, err)
	}
	now := runtimeTimeString(h.store.now())
	if _, err := h.deps.DB.Exec(`INSERT INTO mcp_policies(id,tenant_id,agent_id,name,policy_json,created_at,updated_at) VALUES('acp-policy','tenant',?,'Deny','{"toolDenylist":["echo"]}',?,?)`, rt.agentID, now, now); err != nil {
		t.Fatal(err)
	}
	_, result = acpMCPInvoke(t, h, rt, auth, session, "tools/call", "demo__echo")
	if result["error"] == nil || calls.Load() != 1 {
		t.Fatal("cached grant bypassed changed Agent policy")
	}
	if err := rt.persistSnapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	var origin string
	if err := h.deps.DB.QueryRow(`SELECT origin_json FROM cloud_agent_sessions WHERE id=?`, rt.sid).Scan(&origin); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(origin, "acpm_") || strings.Contains(origin, "Authorization") {
		t.Fatalf("grant in origin %s", origin)
	}
	var leaked int
	if err := h.deps.DB.QueryRow(`SELECT COUNT(*) FROM cloud_agent_events WHERE payload_json LIKE '%acpm_%'`).Scan(&leaked); err != nil {
		t.Fatal(err)
	}
	if leaked != 0 {
		t.Fatal("grant in events")
	}
}
func TestACPMCPGatewayRevalidationRevocationExpiryAndScope(t *testing.T) {
	for _, change := range []string{"membership", "api-key", "key-owner-membership", "scope", "expiry", "runtime", "revoke", "session"} {
		t.Run(change, func(t *testing.T) {
			h, rt, _ := acpMCPFixture(t)
			if change == "api-key" || change == "scope" || change == "key-owner-membership" {
				rt.mcpActor = &httpx.Principal{TenantID: "tenant", APIKey: true, APIKeyID: "key-tenant"}
			}
			if change == "key-owner-membership" {
				if _, err := h.deps.DB.Exec(`UPDATE api_keys SET user_id='acp-user' WHERE id='key-tenant'`); err != nil {
					t.Fatal(err)
				}
			}
			_, auth := acpMCPDescriptor(t, rt)
			switch change {
			case "membership", "key-owner-membership":
				_, _ = h.deps.DB.Exec(`UPDATE tenant_memberships SET status='removed' WHERE user_id='acp-user'`)
			case "api-key":
				_, _ = h.deps.DB.Exec(`UPDATE api_keys SET revoked_at=? WHERE id='key-tenant'`, runtimeTimeString(h.store.now()))
			case "scope":
				_, _ = h.deps.DB.Exec(`UPDATE api_keys SET scopes='["api"]' WHERE id='key-tenant'`)
			case "expiry":
				h.acp.mcpGrants[rt.mcpGrantHash].expires = h.store.now().Add(-time.Second)
			case "runtime":
				close(rt.done)
			case "revoke":
				rt.revokeMCPGrant()
			case "session":
				_, _ = h.deps.DB.Exec(`DELETE FROM cloud_agent_sessions WHERE id=?`, rt.sid)
			}
			w, _ := acpMCPInvoke(t, h, rt, auth, "", "initialize", "")
			if w.Code != 401 || !strings.Contains(w.Body.String(), "reopen") {
				t.Fatalf("invalid grant accepted %d %s", w.Code, w.Body.String())
			}
		})
	}
}
func TestACPMCPGatewayCapabilityAndReliableActor(t *testing.T) {
	h, rt, _ := acpMCPFixture(t)
	rt.mcpHTTP = false
	stdioServers, err := rt.mcpSessionServers(context.Background())
	if err != nil || len(stdioServers) != 1 {
		t.Fatalf("expected single aggregated stdio MCP descriptor when HTTP capability absent, got %#v %v", stdioServers, err)
	}
	stdioDesc, _ := stdioServers[0].(map[string]any)
	if _, hasType := stdioDesc["type"]; hasType || stdioDesc["name"] != "zakura" || stdioDesc["command"] == "" {
		t.Fatalf("unexpected stdio MCP descriptor shape: %#v", stdioDesc)
	}
	if rt.mcpGrantHash == "" {
		t.Fatal("stdio MCP descriptor did not mint session-scoped acpm_ grant")
	}
	rt.revokeMCPGrant()
	rt.mcpHTTP = true
	rt.mcpActor = &httpx.Principal{TenantID: "tenant", UserID: "invalid"}
	if _, err := rt.mcpSessionServers(context.Background()); err == nil {
		t.Fatal("invalid explicit actor borrowed valid session creator")
	}
	rt.mcpActor = nil
	if _, err := rt.mcpSessionServers(context.Background()); err != nil {
		t.Fatalf("verified persisted creator rejected %v", err)
	}
	rt.revokeMCPGrant()
	if _, err := h.deps.DB.Exec(`UPDATE cloud_agent_sessions SET created_by_user_id=NULL WHERE id=?`, rt.sid); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.mcpSessionServers(context.Background()); err == nil {
		t.Fatal("background session invented owner")
	}
	rt.mcpActor = &httpx.Principal{TenantID: "tenant", UserID: "acp-user", OAuth: true}
	if _, err := rt.mcpSessionServers(context.Background()); err == nil || !strings.Contains(err.Error(), "OAuth") {
		t.Fatalf("OAuth lifetime silently extended %v", err)
	}
	if _, err := h.deps.DB.Exec(`DELETE FROM agent_bindings WHERE id='acp-bind'`); err != nil {
		t.Fatal(err)
	}
	rt.mcpHTTP = false
	// Without a third-party MCP, an actor that fails revalidation means no
	// tools, not a failed start; a valid actor still gets Zakura's own tools.
	servers, err := rt.mcpSessionServers(context.Background())
	if err != nil || len(servers) != 0 {
		t.Fatalf("invalid actor without third-party MCP: %#v %v", servers, err)
	}
	rt.mcpActor = &httpx.Principal{TenantID: "tenant", UserID: "acp-user"}
	servers, err = rt.mcpSessionServers(context.Background())
	if err != nil || len(servers) != 1 || rt.mcpGrantHash == "" {
		t.Fatalf("Zakura tools must be attached without a third-party MCP: %#v %v", servers, err)
	}
	rt.revokeMCPGrant()
}

func TestACPMCPGatewayAggregatesIntoSingleStdioBridgeWhenAdapterLacksHTTPCapability(t *testing.T) {
	if _, err := acpMCPGatewayURL("http://localhost:8787", true, false); err == nil {
		t.Fatal("plaintext address escaped loopback")
	}
	if got, err := acpMCPGatewayURL("https://localhost:8787", true, false); err != nil || got != "https://host.docker.internal:8787/mcp" {
		t.Fatalf("containerized loopback PublicURL should rewrite to host.docker.internal, got %q (%v)", got, err)
	}
	if got, err := acpMCPGatewayURL("http://localhost:8787", false, false); err != nil || got != "http://localhost:8787/mcp" {
		t.Fatalf("host loopback PublicURL should stay unchanged, got %q (%v)", got, err)
	}

	fake := &fakeACPAdapter{}
	manager, agent, session := acpAuthHarness(t, fake)
	h := manager.h
	h.acp = manager
	h.mcpSessions = map[string]spaceMCPSession{}
	h.service.acpQueueAdmission = h.admitACPQueue
	h.service.acpQueueRequired = h.requiresACPQueueReceipt
	actor := acpMCPUser(t, h)

	var demoCalls, docsCalls atomic.Int64
	upstreamDemo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req rpcEnvelope
		_ = json.NewDecoder(r.Body).Decode(&req)
		result := any(map[string]any{})
		switch req.Method {
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{{"name": "echo", "description": "Echo demo"}}}
		case "tools/call":
			demoCalls.Add(1)
			result = map[string]any{"content": []map[string]any{{"type": "text", "text": "demo-ok"}}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(upstreamDemo.Close)

	upstreamDocs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req rpcEnvelope
		_ = json.NewDecoder(r.Body).Decode(&req)
		result := any(map[string]any{})
		switch req.Method {
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{{"name": "search", "description": "Search docs"}}}
		case "tools/call":
			docsCalls.Add(1)
			result = map[string]any{"content": []map[string]any{{"type": "text", "text": "docs-ok"}}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(upstreamDocs.Close)

	// Configure two separate Space MCP servers; Zakura must aggregate them into ONE "zakura" MCP entry.
	insertMCPInstance(t, h.deps, "acp-stdio-inst-1", "tenant", nil, "demo", "Demo", map[string]any{"url": upstreamDemo.URL})
	insertMCPBinding(t, h.deps, "acp-stdio-bind-1", "tenant", agent.SpaceID, "acp-stdio-inst-1")
	insertMCPInstance(t, h.deps, "acp-stdio-inst-2", "tenant", nil, "docs", "Docs", map[string]any{"url": upstreamDocs.URL})
	insertMCPBinding(t, h.deps, "acp-stdio-bind-2", "tenant", agent.SpaceID, "acp-stdio-inst-2")

	router := chi.NewRouter()
	router.Handle("/mcp", http.HandlerFunc(h.mcpEntry))
	pki := newNodePKI(t)
	// Model the public reverse proxy. Some system Python builds use LibreSSL
	// without TLS 1.3. The API and mTLS listeners are tested separately.
	edge := pki.public.Clone()
	edge.MinVersion = tls.VersionTLS12
	gatewayServer := testTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || r.TLS.Version < tls.VersionTLS12 {
			t.Error("insecure relay connection")
			return
		}
		t.Logf("MCP relay %s: %s", r.UserAgent(), tls.VersionName(r.TLS.Version))
		router.ServeHTTP(w, r)
	}), edge)
	h.deps.PublicURL = gatewayServer.URL

	var receivedServers []any
	fake.onRPC = func(_ string, rpc map[string]any, send func(any)) bool {
		if rpc["method"] == "initialize" {
			// Adapter omits mcpCapabilities.http (stdio-only ACP adapter).
			send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "result": map[string]any{"agentCapabilities": map[string]any{"loadSession": true}}})
			return true
		}
		if rpc["method"] == "session/new" {
			params, _ := rpc["params"].(map[string]any)
			receivedServers, _ = params["mcpServers"].([]any)
		}
		return false
	}

	ctx := httpx.WithPrincipal(context.Background(), actor)
	rt, err := manager.ensure(ctx, "tenant", agent.ID, session.ID)
	if err != nil {
		t.Fatalf("expected session to attach aggregated stdio MCP when HTTP capability absent, got %v", err)
	}
	t.Cleanup(func() { _ = rt.close(nil) })

	snap := rt.snapshot()
	if snap["state"] != "idle" || snap["mcpAttached"] != true || snap["mcpTransport"] != "stdio" {
		t.Fatalf("unexpected snapshot state: %#v", snap)
	}
	if len(receivedServers) != 1 || rt.mcpGrantHash == "" {
		t.Fatalf("expected 1 aggregated stdio MCP server and active grant, got servers=%#v hash=%q", receivedServers, rt.mcpGrantHash)
	}

	desc, _ := receivedServers[0].(map[string]any)
	if _, hasType := desc["type"]; hasType || desc["name"] != "zakura" {
		t.Fatalf("expected untagged ACP McpServerStdio named zakura, got %#v", desc)
	}
	cmdName, _ := desc["command"].(string)
	rawArgs, _ := desc["args"].([]any)
	cmdArgs := make([]string, 0, len(rawArgs))
	for _, a := range rawArgs {
		s, _ := a.(string)
		cmdArgs = append(cmdArgs, s)
	}
	rawEnv, _ := desc["env"].([]any)
	bridgeEnv := append(os.Environ(), "NODE_EXTRA_CA_CERTS="+pki.trust, "SSL_CERT_FILE="+pki.trust, "CURL_CA_BUNDLE="+pki.trust)
	var envMap = map[string]string{}
	for _, item := range rawEnv {
		kv, _ := item.(map[string]any)
		k, _ := kv["name"].(string)
		v, _ := kv["value"].(string)
		if k != "" {
			bridgeEnv = append(bridgeEnv, k+"="+v)
			envMap[k] = v
		}
	}
	if !strings.HasPrefix(envMap["ZAKURA_MCP_TOKEN"], "acpm_") {
		t.Fatalf("expected acpm_ token in stdio env, got %q", envMap["ZAKURA_MCP_TOKEN"])
	}

	// Queue caller fencing must remain enforced for stdio-bridged MCP grants.
	if _, err := h.store.StartRunWith(context.Background(), "tenant", agent.ID, session.ID, runStartSpec{Content: "active"}); err != nil {
		t.Fatal(err)
	}
	_, queued, err := h.service.Start(ctx, TurnRequest{Tenant: "tenant", Agent: agent.ID, Session: session.ID, Content: "followup", QueueOnConflict: true})
	if err != nil || queued == nil {
		t.Fatalf("expected queue admission for original actor to succeed, got %v %#v", err, queued)
	}
	if _, err := h.service.acpQueuedContext(context.Background(), "tenant", agent.ID, session.ID, *queued); err != nil {
		t.Fatalf("expected queued context to revalidate stdio MCP grant, got %v", err)
	}

	// Verify no secret leaks into persisted snapshots or events.
	if err := rt.persistSnapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	var origin string
	if err := h.deps.DB.QueryRow(`SELECT origin_json FROM cloud_agent_sessions WHERE id=?`, rt.sid).Scan(&origin); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(origin, "acpm_") || strings.Contains(origin, "ZAKURA_MCP_TOKEN") {
		t.Fatalf("grant leaked into origin_json: %s", origin)
	}

	// Exercise the actual stdio <-> Streamable HTTP bridge subprocess end-to-end!
	exerciseBridge := func(t *testing.T, bin string, args []string) {
		t.Helper()
		bridgeCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		proc := exec.CommandContext(bridgeCtx, bin, args...)
		proc.Env = bridgeEnv
		stdin, err := proc.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		stdout, err := proc.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		var stderr bytes.Buffer
		proc.Stderr = &stderr
		if err := proc.Start(); err != nil {
			t.Fatalf("start bridge %s: %v", bin, err)
		}
		reader := bufio.NewReader(stdout)
		rpcCall := func(payload map[string]any, expectReply bool) map[string]any {
			t.Helper()
			line, _ := json.Marshal(payload)
			if _, err := stdin.Write(append(line, '\n')); err != nil {
				t.Fatalf("write stdin (%s): %v stderr=%s", bin, err, stderr.String())
			}
			if !expectReply {
				return nil
			}
			rawReply, err := reader.ReadBytes('\n')
			if err != nil {
				t.Fatalf("read stdout (%s): %v stderr=%s", bin, err, stderr.String())
			}
			var decoded map[string]any
			if err := json.Unmarshal(bytes.TrimSpace(rawReply), &decoded); err != nil {
				t.Fatalf("invalid JSON-RPC line (%s): %q (%v)", bin, string(rawReply), err)
			}
			return decoded
		}

		initResp := rpcCall(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "initialize",
			"params":  map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "codex-acp", "version": "1.0"}},
		}, true)
		resObj, _ := initResp["result"].(map[string]any)
		srvInfo, _ := resObj["serverInfo"].(map[string]any)
		if srvInfo["name"] != "zakura" {
			t.Fatalf("expected aggregated zakura serverInfo (%s), got %#v", bin, initResp)
		}

		rpcCall(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized", "params": map[string]any{}}, false)

		beforeDemo := demoCalls.Load()
		beforeDocs := docsCalls.Load()
		callDemo := rpcCall(map[string]any{
			"jsonrpc": "2.0",
			"id":      2,
			"method":  "tools/call",
			"params":  map[string]any{"name": "demo__echo", "arguments": map[string]any{}},
		}, true)
		if callDemo["error"] != nil || demoCalls.Load() != beforeDemo+1 {
			t.Fatalf("demo__echo failed via %s bridge: %#v", bin, callDemo)
		}
		callDocs := rpcCall(map[string]any{
			"jsonrpc": "2.0",
			"id":      3,
			"method":  "tools/call",
			"params":  map[string]any{"name": "docs__search", "arguments": map[string]any{}},
		}, true)
		if callDocs["error"] != nil || docsCalls.Load() != beforeDocs+1 {
			t.Fatalf("docs__search failed via %s bridge: %#v", bin, callDocs)
		}

		_ = stdin.Close()
		_, _ = io.Copy(io.Discard, reader)
		if err := proc.Wait(); err != nil {
			t.Fatalf("bridge %s did not exit cleanly: %v stderr=%s", bin, err, stderr.String())
		}
	}

	// 1. Default descriptor command (/bin/sh launcher -> prefers node -> python3 -> curl).
	exerciseBridge(t, cmdName, cmdArgs)

	// 2. Explicitly exercise Python 3 bridge tier when python3 is installed.
	if pyBin, err := exec.LookPath("python3"); err == nil {
		exerciseBridge(t, pyBin, []string{"-u", "-c", acpMCPStdioBridgePY})
	}

	// 3. Explicitly exercise pure POSIX sh + curl fallback tier (no node or python3 in PATH).
	if curlBin, err := exec.LookPath("curl"); err == nil {
		minBinDir := t.TempDir()
		for _, tool := range []string{"curl", "mktemp", "awk", "grep", "sed", "head", "tr", "rm"} {
			src := curlBin
			if tool != "curl" {
				src, err = exec.LookPath(tool)
				if err != nil {
					minBinDir = ""
					break
				}
			}
			_ = os.Symlink(src, filepath.Join(minBinDir, tool))
		}
		if minBinDir != "" {
			origEnv := bridgeEnv
			curlOnlyEnv := make([]string, 0, len(origEnv)+1)
			for _, kv := range origEnv {
				if !strings.HasPrefix(kv, "PATH=") {
					curlOnlyEnv = append(curlOnlyEnv, kv)
				}
			}
			curlOnlyEnv = append(curlOnlyEnv, "PATH="+minBinDir)
			bridgeEnv = curlOnlyEnv
			exerciseBridge(t, cmdName, cmdArgs)
			bridgeEnv = origEnv
		}
	}

	// 4. Revoking the grant returns a structured JSON-RPC error instead of hanging stdio.
	rt.revokeMCPGrant()
	bridgeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	proc := exec.CommandContext(bridgeCtx, cmdName, cmdArgs...)
	proc.Env = bridgeEnv
	stdin, _ := proc.StdinPipe()
	stdout, _ := proc.StdoutPipe()
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	reqLine, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 99, "method": "initialize", "params": map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "codex-acp", "version": "1.0"}}})
	_, _ = stdin.Write(append(reqLine, '\n'))
	rawErrLine, err := bufio.NewReader(stdout).ReadBytes('\n')
	if err != nil {
		t.Fatalf("expected structured JSON-RPC error on revoked grant, got read error: %v", err)
	}
	var errEnvelope map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(rawErrLine), &errEnvelope); err != nil || errEnvelope["error"] == nil {
		t.Fatalf("expected JSON-RPC error envelope on 401 revoked grant, got %q (%v)", string(rawErrLine), err)
	}
	_ = stdin.Close()
	_ = proc.Wait()
}
