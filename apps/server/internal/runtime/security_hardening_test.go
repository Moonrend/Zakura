// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
)

func newTestSecurityHandler(t *testing.T) (*handler, chi.Router) {
	t.Helper()
	d := testDeps(t)
	h := &handler{deps: d, store: NewStore(d), mcpSessions: map[string]spaceMCPSession{}, otelLimits: newOTelLimiter()}
	h.hub = newRunnerHub(d)
	h.service = NewService(h.store)
	h.acp = newACPRuntimeManager(h)
	r := chi.NewRouter()
	r.Route("/api", func(api chi.Router) {
		api.Use(h.resourceScopeMiddleware)
		h.registerCore(api)
		h.registerAutomation(api)
		h.registerInteractions(api)
		h.registerZakuraBotApp(api)
		h.registerSkills(api)
		h.registerWorkspace(api)
	})
	return h, r
}

func serveAs(r chi.Router, p httpx.Principal, method, path string, body any) *httptest.ResponseRecorder {
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(httpx.WithPrincipal(req.Context(), p))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestC01HeartbeatCrossTenantIDORBlocked(t *testing.T) {
	h, r := newTestSecurityHandler(t)
	seedTenant(t, h.deps, "tenant-a")
	seedTenant(t, h.deps, "tenant-b")
	ctx := context.Background()
	spaceA, _ := h.store.CreateSpace(ctx, "tenant-a", Space{Name: "SA"})
	agentA, _ := h.store.CreateAgent(ctx, "tenant-a", Agent{Name: "A", SpaceID: spaceA.ID})

	ownerA := httpx.Principal{TenantID: "tenant-a", UserID: "ua", Role: "owner"}
	ownerB := httpx.Principal{TenantID: "tenant-b", UserID: "ub", Role: "owner"}

	w := serveAs(r, ownerA, http.MethodPatch, "/api/agents/"+agentA.ID+"/heartbeat", map[string]any{
		"enabled": true, "intervalMinutes": 15, "prompt": "original prompt",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("ownerA patch heartbeat: %d %s", w.Code, w.Body.String())
	}

	w = serveAs(r, ownerB, http.MethodPatch, "/api/agents/"+agentA.ID+"/heartbeat", map[string]any{
		"enabled": true, "intervalMinutes": 5, "prompt": "hijacked prompt",
	})
	if w.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant heartbeat patch got %d want 404: %s", w.Code, w.Body.String())
	}

	var prompt string
	if err := h.deps.DB.QueryRow(`SELECT prompt FROM agent_heartbeats WHERE agent_id=? AND tenant_id='tenant-a'`, agentA.ID).Scan(&prompt); err != nil || prompt != "original prompt" {
		t.Fatalf("victim heartbeat modified: prompt=%q err=%v", prompt, err)
	}
}

func TestC02PlatformServicesAccessControlAndRedaction(t *testing.T) {
	h, r := newTestSecurityHandler(t)
	seedTenant(t, h.deps, "tenant-a")
	now := runtimeTimeString(h.store.now())
	enc, err := secretBox(h.deps.Secret, "platform-service:searxng", []byte(`{"image":"searxng/searxng:latest","env":["SECRET_KEY=topsecret","HOST=0.0.0.0"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := h.deps.Gorm.Table("platform_services").Create(map[string]any{
		"id": "ps-1", "service_key": "searxng", "mode": "managed", "desired_state": "running",
		"status": "running", "health_status": "healthy", "config_enc": enc,
		"endpoint_url": "http://10.0.0.5:8080", "containers_json": `["container-secret-id"]`,
		"created_at": now, "updated_at": now,
	}).Error; err != nil {
		t.Fatal(err)
	}

	member := httpx.Principal{TenantID: "tenant-a", UserID: "u1", Role: "owner", IsPlatformAdmin: false}
	admin := httpx.Principal{TenantID: "tenant-a", UserID: "admin", Role: "owner", IsPlatformAdmin: true}

	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/platform-services/searxng/logs"},
		{http.MethodGet, "/api/platform-services/searxng/diagnostics"},
		{http.MethodPost, "/api/platform-services/searxng/health"},
		{http.MethodPost, "/api/platform-services/searxng/start"},
		{http.MethodGet, "/api/platform-services/meta/quotas"},
		{http.MethodGet, "/api/platform-services/meta/usage"},
	} {
		if w := serveAs(r, member, tc.method, tc.path, nil); w.Code != http.StatusForbidden {
			t.Fatalf("%s %s non-admin got %d want 403", tc.method, tc.path, w.Code)
		}
	}

	// Non-admin list & get redact endpointUrl, containers, envKeys.
	w := serveAs(r, member, http.MethodGet, "/api/platform-services/searxng", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("get platform service: %d %s", w.Code, w.Body.String())
	}
	var nonAdminBody map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &nonAdminBody)
	svc := nonAdminBody["service"].(map[string]any)
	if svc["endpointUrl"] != nil {
		t.Fatalf("non-admin leaked endpointUrl: %#v", svc["endpointUrl"])
	}
	if containers, _ := svc["containers"].([]any); len(containers) != 0 {
		t.Fatalf("non-admin leaked containers: %#v", containers)
	}
	if envKeys, _ := svc["config"].(map[string]any)["envKeys"].([]any); len(envKeys) != 0 {
		t.Fatalf("non-admin leaked envKeys: %#v", envKeys)
	}
	if detail := svc["lifecycle"].(map[string]any)["detail"]; detail != nil {
		t.Fatalf("non-admin leaked lifecycle.detail: %#v", detail)
	}

	// Platform admin sees full details and quotas/usage.
	w = serveAs(r, admin, http.MethodGet, "/api/platform-services/searxng", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("admin get platform service: %d", w.Code)
	}
	var adminBody map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &adminBody)
	adminSvc := adminBody["service"].(map[string]any)
	if adminSvc["endpointUrl"] != "http://10.0.0.5:8080" {
		t.Fatalf("admin missing endpointUrl: %#v", adminSvc["endpointUrl"])
	}
	if envKeys, _ := adminSvc["config"].(map[string]any)["envKeys"].([]any); len(envKeys) != 2 {
		t.Fatalf("admin missing envKeys: %#v", envKeys)
	}
	if w := serveAs(r, admin, http.MethodGet, "/api/platform-services/meta/quotas", nil); w.Code != http.StatusOK {
		t.Fatalf("admin quotas got %d", w.Code)
	}
	if w := serveAs(r, admin, http.MethodGet, "/api/platform-services/meta/usage", nil); w.Code != http.StatusOK {
		t.Fatalf("admin usage got %d", w.Code)
	}
}

func TestC08WebSSRFProtectionAndAdminGating(t *testing.T) {
	h, r := newTestSecurityHandler(t)
	h.deps.ProviderTestPrivate = false
	h.deps.AllowPrivateUpstreams = false
	h.deps.MultiTenant = true
	h.service = NewService(h.store)

	seedTenant(t, h.deps, "tenant-a")
	ctx := context.Background()
	space, _ := h.store.CreateSpace(ctx, "tenant-a", Space{Name: "S"})
	agent, _ := h.store.CreateAgent(ctx, "tenant-a", Agent{Name: "A", SpaceID: space.ID})

	// A member an admin denied plugins.manage (web search and fetch settings).
	member := httpx.Principal{TenantID: "tenant-a", UserID: "u1", Role: "member", Permissions: perm.Effective("member", false, "", `{"plugins.manage":"deny"}`)}
	if w := serveAs(r, member, http.MethodPut, "/api/capabilities/web-fetch", map[string]any{"allowPrivateHosts": true}); w.Code != http.StatusForbidden {
		t.Fatalf("member putWebFetch got %d want 403", w.Code)
	}
	if w := serveAs(r, member, http.MethodPut, "/api/capabilities/web-search", map[string]any{"defaultEngine": "tavily"}); w.Code != http.StatusForbidden {
		t.Fatalf("member putWebSearch got %d want 403", w.Code)
	}

	// Tenant allowPrivateHosts=true must be ignored when !AllowPrivateProviders() / MultiTenant.
	if err := h.putSetting(ctx, "tenant:tenant-a", "web-fetch", map[string]any{
		"allowPrivateHosts": true,
		"defaultBackend":    "firecrawl",
		"backends": map[string]any{
			"firecrawl": map[string]any{"enabled": true, "baseUrl": "http://127.0.0.1:9999", "apiKey": "k"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	cfg, err := h.effectiveWeb(ctx, "tenant-a", space.ID, agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.fetch.AllowPrivateHosts {
		t.Fatal("allowPrivateHosts must be ignored in multi-tenant / non-private mode")
	}
	if cfg.fetch.PlatformManaged {
		t.Fatal("tenant-supplied baseUrl must not be marked PlatformManaged")
	}
	if _, err := h.runWebFetch(ctx, "tenant-a", agent.ID, json.RawMessage(`{"url":"https://example.com"}`)); err == nil || !strings.Contains(err.Error(), "unsafe") {
		t.Fatalf("expected private tenant baseUrl rejection, got: %v", err)
	}

	// Tenant-configured search baseUrl pointing to metadata IP is blocked.
	if err := h.putSetting(ctx, "tenant:tenant-a", "web-search", map[string]any{
		"defaultEngine": "tavily",
		"engines": map[string]any{
			"tavily": map[string]any{"enabled": true, "apiKey": "k", "baseUrl": "http://169.254.169.254"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.runWebSearch(ctx, "tenant-a", agent.ID, json.RawMessage(`{"query":"test"}`)); err == nil || !strings.Contains(err.Error(), "unsafe") {
		t.Fatalf("expected metadata SSRF rejection in web_search, got: %v", err)
	}

	// Platform-managed endpoint in platform_services sets PlatformManaged=true.
	now := runtimeTimeString(h.store.now())
	_ = h.deps.Gorm.Table("platform_services").Create(map[string]any{
		"id": "ps-searx", "service_key": "searxng", "mode": "managed", "desired_state": "running",
		"status": "running", "health_status": "healthy", "config_enc": "",
		"endpoint_url": "http://127.0.0.1:18080", "containers_json": "[]", "created_at": now, "updated_at": now,
	}).Error
	if err := h.putSetting(ctx, "tenant:tenant-a", "web-search", map[string]any{"defaultEngine": "searxng"}); err != nil {
		t.Fatal(err)
	}
	cfg, err = h.effectiveWeb(ctx, "tenant-a", space.ID, agent.ID)
	if err != nil || !cfg.search.PlatformManaged || cfg.search.BaseURL != "http://127.0.0.1:18080" {
		t.Fatalf("expected platform-managed searxng, got err=%v cfg=%+v", err, cfg.search)
	}
}

func TestH02ResourceBoundOAuthScopeEnforcement(t *testing.T) {
	h, r := newTestSecurityHandler(t)
	seedTenant(t, h.deps, "tenant-a")
	ctx := context.Background()
	space1, _ := h.store.CreateSpace(ctx, "tenant-a", Space{Name: "S1"})
	space2, _ := h.store.CreateSpace(ctx, "tenant-a", Space{Name: "S2"})
	agent1, _ := h.store.CreateAgent(ctx, "tenant-a", Agent{Name: "A1", SpaceID: space1.ID})
	agent2, _ := h.store.CreateAgent(ctx, "tenant-a", Agent{Name: "A2", SpaceID: space2.ID})

	spaceOAuth := httpx.Principal{TenantID: "tenant-a", UserID: "u1", Role: "owner", OAuth: true, OAuthScope: "api", SpaceID: space1.ID}
	agentOAuth := httpx.Principal{TenantID: "tenant-a", UserID: "u1", Role: "owner", OAuth: true, OAuthScope: "api", SpaceID: space1.ID, AgentID: agent1.ID}
	unboundOAuth := httpx.Principal{TenantID: "tenant-a", UserID: "u1", Role: "owner", OAuth: true, OAuthScope: "api"}

	// Bound OAuth cannot enter tenant-wide routes.
	if w := serveAs(r, spaceOAuth, http.MethodGet, "/api/model-upstreams", nil); w.Code != http.StatusForbidden {
		t.Fatalf("space-bound OAuth reached tenant route: %d", w.Code)
	}
	if w := serveAs(r, spaceOAuth, http.MethodGet, "/api/spaces/"+space2.ID, nil); w.Code != http.StatusNotFound {
		t.Fatalf("space-bound OAuth reached foreign space: %d", w.Code)
	}
	if w := serveAs(r, agentOAuth, http.MethodGet, "/api/agents/"+agent2.ID, nil); w.Code != http.StatusNotFound {
		t.Fatalf("agent-bound OAuth reached foreign agent: %d", w.Code)
	}
	if w := serveAs(r, agentOAuth, http.MethodGet, "/api/spaces/"+space1.ID+"/gateway/config", nil); w.Code != http.StatusNotFound && w.Code != http.StatusForbidden {
		t.Fatalf("agent-bound OAuth reached space gateway config: %d", w.Code)
	}
	// listSpaces and listAgents filter for bound OAuth.
	w := serveAs(r, spaceOAuth, http.MethodGet, "/api/spaces", nil)
	var spaces []map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &spaces)
	if len(spaces) != 1 || spaces[0]["id"] != space1.ID {
		t.Fatalf("space-bound OAuth listSpaces leaked: %#v", spaces)
	}
	w = serveAs(r, agentOAuth, http.MethodGet, "/api/agents", nil)
	var agents []map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &agents)
	if len(agents) != 1 || agents[0]["id"] != agent1.ID {
		t.Fatalf("agent-bound OAuth listAgents leaked: %#v", agents)
	}
	// OAuth tokens (even unbound) cannot perform provider admin actions.
	if interactiveCan(unboundOAuth, perm.ModelsManage) {
		t.Fatal("OAuth token should not pass provider administration")
	}
}

func seedTestUser(t *testing.T, h *handler, id, email string) {
	t.Helper()
	now := runtimeTimeString(h.store.now())
	if _, err := h.deps.DB.Exec(`INSERT INTO users(id,email,password_hash,name,status,is_platform_admin,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)`, id, email, "x", id, "active", false, now, now); err != nil {
		t.Fatal(err)
	}
}

func TestH03ZakuraBotSessionIsolation(t *testing.T) {
	h, r := newTestSecurityHandler(t)
	seedTenant(t, h.deps, "tenant-a")
	seedTestUser(t, h, "user-a", "a@example.test")
	seedTestUser(t, h, "user-b", "b@example.test")
	ctx := context.Background()
	space, _ := h.store.CreateSpace(ctx, "tenant-a", Space{Name: "S"})
	agent, _ := h.store.CreateAgent(ctx, "tenant-a", Agent{Name: "A", SpaceID: space.ID})

	originA, _ := json.Marshal(map[string]any{"platform": "zakurabot", "bindingId": "b1", "userId": "user-a"})
	botSess, err := h.store.CreateSession(ctx, "tenant-a", "user-a", agent.ID, Session{Title: "Secret Bot Chat", Kind: "system", Origin: originA})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = h.store.AppendEvent(ctx, "tenant-a", agent.ID, botSess.ID, "user_message", nil, map[string]any{"content": "top-secret-phrase"})
	pubSess, _ := h.store.CreateSession(ctx, "tenant-a", "user-a", agent.ID, Session{Title: "Shared Chat", Kind: "chat"})

	userA := httpx.Principal{TenantID: "tenant-a", UserID: "user-a", Role: "member"}
	userB := httpx.Principal{TenantID: "tenant-a", UserID: "user-b", Role: "owner"}
	apiKey := httpx.Principal{TenantID: "tenant-a", UserID: "api-key", Role: "api_key", APIKey: true, APIKeyScopes: `["*"]`}

	// User A sees both sessions.
	w := serveAs(r, userA, http.MethodGet, "/api/agents/"+agent.ID+"/cloud/sessions", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), botSess.ID) || !strings.Contains(w.Body.String(), pubSess.ID) {
		t.Fatalf("userA listSessions: %d %s", w.Code, w.Body.String())
	}

	// User B and API key cannot list, get, patch, delete, sendMessage, search, or subscribe to User A's zakurabot session.
	for _, actor := range []httpx.Principal{userB, apiKey} {
		w := serveAs(r, actor, http.MethodGet, "/api/agents/"+agent.ID+"/cloud/sessions", nil)
		if strings.Contains(w.Body.String(), botSess.ID) {
			t.Fatalf("actor %+v saw user-a zakurabot session in listSessions", actor)
		}
		if w := serveAs(r, actor, http.MethodGet, "/api/agents/"+agent.ID+"/cloud/sessions/"+botSess.ID, nil); w.Code != http.StatusNotFound {
			t.Fatalf("actor %+v got %d on getSession want 404", actor, w.Code)
		}
		if w := serveAs(r, actor, http.MethodPatch, "/api/agents/"+agent.ID+"/cloud/sessions/"+botSess.ID, map[string]any{"title": "pwn"}); w.Code != http.StatusNotFound {
			t.Fatalf("actor %+v got %d on patchSession want 404", actor, w.Code)
		}
		if w := serveAs(r, actor, http.MethodPost, "/api/agents/"+agent.ID+"/cloud/sessions/"+botSess.ID+"/messages", map[string]any{"content": "hi"}); w.Code != http.StatusNotFound {
			t.Fatalf("actor %+v got %d on sendMessage want 404", actor, w.Code)
		}
		if w := serveAs(r, actor, http.MethodPost, "/api/agents/"+agent.ID+"/sessions/"+botSess.ID+"/ask-user", map[string]any{"requestId": "q1"}); w.Code != http.StatusNotFound {
			t.Fatalf("actor %+v got %d on resolveQuestion want 404", actor, w.Code)
		}
		if w := serveAs(r, actor, http.MethodDelete, "/api/agents/"+agent.ID+"/cloud/sessions/"+botSess.ID, nil); w.Code != http.StatusNotFound {
			t.Fatalf("actor %+v got %d on deleteSession want 404", actor, w.Code)
		}
		w = serveAs(r, actor, http.MethodGet, "/api/cloud/search?agentId="+agent.ID+"&q=top-secret-phrase", nil)
		if strings.Contains(w.Body.String(), botSess.ID) {
			t.Fatalf("actor %+v leaked zakurabot session via searchHistory: %s", actor, w.Body.String())
		}

		// Socket.IO subscribeSession & syncSubscribe deny access.
		client := &realtimeClient{id: "rt-1", h: h, principal: actor, authed: true, subs: map[string]context.CancelFunc{}, syncSubs: map[string]bool{}, done: make(chan struct{}), send: func(string) error { return nil }}
		var ack map[string]any
		_ = client.subscribeSession(map[string]any{"agentId": agent.ID, "sessionId": botSess.ID}, func(v any) { ack, _ = v.(map[string]any) })
		if ack["ok"] != false {
			t.Fatalf("actor %+v subscribed to zakurabot session via Socket.IO: %#v", actor, ack)
		}
		ack = nil
		_ = client.syncSubscribe(map[string]any{"agentId": agent.ID, "sessionId": botSess.ID}, func(v any) { ack, _ = v.(map[string]any) })
		if ack["ok"] != false {
			t.Fatalf("actor %+v sync-subscribed to zakurabot session via Socket.IO: %#v", actor, ack)
		}
	}
	if w := serveAs(r, userB, http.MethodPost, "/api/agents/"+agent.ID+"/sessions/"+botSess.ID+"/approvals", map[string]any{"requestId": "a1", "decision": "approved"}); w.Code != http.StatusNotFound {
		t.Fatalf("userB resolveApproval on userA zakurabot session got %d want 404", w.Code)
	}
}

func TestH04SocketIOSecurityHardening(t *testing.T) {
	h, _ := newTestSecurityHandler(t)
	h.deps.MultiTenant = true
	seedTenant(t, h.deps, "tenant-a")
	ctx := context.Background()
	space1, _ := h.store.CreateSpace(ctx, "tenant-a", Space{Name: "S1"})
	space2, _ := h.store.CreateSpace(ctx, "tenant-a", Space{Name: "S2"})
	agent1, _ := h.store.CreateAgent(ctx, "tenant-a", Agent{Name: "A1", SpaceID: space1.ID})
	agent2, _ := h.store.CreateAgent(ctx, "tenant-a", Agent{Name: "A2", SpaceID: space2.ID})
	sess2, _ := h.store.CreateSession(ctx, "tenant-a", "", agent2.ID, Session{})

	// 1. API key without "api" scope (e.g. gateway-only) is rejected by authenticateRealtime.
	now := runtimeTimeString(h.store.now())
	rawGatewayKey := "zak_gateway_only_token"
	sum := sha256.Sum256([]byte(rawGatewayKey))
	if _, err := h.deps.DB.Exec(`INSERT INTO api_keys(id,tenant_id,name,key_prefix,key_hash,scopes,created_at) VALUES('gw-key','tenant-a','gw','zak_gw',?,'["gateway"]',?)`, hex.EncodeToString(sum[:]), now); err != nil {
		t.Fatal(err)
	}
	if _, err := h.authenticateRealtime(ctx, rawGatewayKey); err == nil {
		t.Fatal("gateway-only API key was accepted by authenticateRealtime")
	}

	// 2. Revoked JWT session is rejected by authenticateRealtime.
	userToken := seedProviderAdmin(t, h.deps, "tenant-revoked")
	if _, err := h.authenticateRealtime(ctx, userToken); err != nil {
		t.Fatalf("valid user token rejected: %v", err)
	}
	_, _ = h.deps.DB.Exec(`UPDATE user_sessions SET revoked_at=? WHERE tenant_id='tenant-revoked'`, now)
	if _, err := h.authenticateRealtime(ctx, userToken); err == nil {
		t.Fatal("revoked user session was accepted by authenticateRealtime")
	}

	// 3. Space1-bound client cannot subscribeSession or syncSubscribe to Space2's agent.
	boundClient := &realtimeClient{
		id: "bound-1", h: h, authed: true,
		principal: httpx.Principal{TenantID: "tenant-a", UserID: "api-key", APIKey: true, SpaceID: space1.ID},
		subs:      map[string]context.CancelFunc{}, syncSubs: map[string]bool{}, done: make(chan struct{}),
		send: func(string) error { return nil },
	}
	var ack map[string]any
	_ = boundClient.subscribeSession(map[string]any{"agentId": agent2.ID, "sessionId": sess2.ID}, func(v any) { ack, _ = v.(map[string]any) })
	if ack["ok"] != false {
		t.Fatalf("bound client subscribed to foreign space agent: %#v", ack)
	}
	ack = nil
	_ = boundClient.syncSubscribe(map[string]any{"agentId": agent2.ID, "sessionId": sess2.ID}, func(v any) { ack, _ = v.(map[string]any) })
	if ack["ok"] != false {
		t.Fatalf("bound client sync-subscribed to foreign space agent: %#v", ack)
	}

	// 4. updatePresence cannot spoof userId or email.
	var received []string
	userClient := &realtimeClient{
		id: "u-client", h: h, authed: true,
		principal: httpx.Principal{TenantID: "tenant-a", UserID: "real-user", Email: "real@example.test", Role: "owner"},
		subs:      map[string]context.CancelFunc{}, syncSubs: map[string]bool{}, done: make(chan struct{}),
		send: func(pkt string) error { received = append(received, pkt); return nil },
	}
	var boundReceived []string
	boundClient.send = func(pkt string) error { boundReceived = append(boundReceived, pkt); return nil }
	var adminReceived []string
	adminClient := &realtimeClient{
		id: "admin-client", h: h, authed: true,
		principal: httpx.Principal{TenantID: "tenant-a", UserID: "padmin", Role: "owner", IsPlatformAdmin: true},
		subs:      map[string]context.CancelFunc{}, syncSubs: map[string]bool{}, done: make(chan struct{}),
		send: func(pkt string) error { adminReceived = append(adminReceived, pkt); return nil },
	}
	realtimeHub.Lock()
	realtimeHub.clients[userClient.id] = userClient
	realtimeHub.clients[boundClient.id] = boundClient
	realtimeHub.clients[adminClient.id] = adminClient
	realtimeHub.Unlock()
	defer func() {
		realtimeHub.Lock()
		delete(realtimeHub.clients, userClient.id)
		delete(realtimeHub.clients, boundClient.id)
		delete(realtimeHub.clients, adminClient.id)
		realtimeHub.Unlock()
	}()

	userClient.updatePresence(map[string]any{"userId": "spoofed", "email": "spoofed@evil.test", "agentId": agent2.ID, "pane": "chat"})
	if len(received) == 0 || strings.Contains(received[0], `"spoofed"`) || !strings.Contains(received[0], `"real-user"`) || !strings.Contains(received[0], `"real@example.test"`) {
		t.Fatalf("updatePresence allowed identity spoofing: %#v", received)
	}
	// Space1-bound client must NOT receive Space2 presence update.
	if len(boundReceived) != 0 {
		t.Fatalf("space1-bound client received space2 broadcast: %#v", boundReceived)
	}
	// Space1-bound client DOES receive Space1 event.
	broadcastTenant("tenant-a", "platform", map[string]any{"agentId": agent1.ID}, "")
	if len(boundReceived) != 1 {
		t.Fatalf("space1-bound client did not receive own-space broadcast: %#v", boundReceived)
	}

	// 5. broadcastPlatform in MultiTenant mode only delivers to platform admins (not tenant owners).
	received = nil
	adminReceived = nil
	broadcastPlatform("platform", map[string]any{"type": "platform_service_progress"})
	if len(received) != 0 || len(adminReceived) != 1 {
		t.Fatalf("broadcastPlatform multi-tenant leak: owner=%d admin=%d", len(received), len(adminReceived))
	}
}

func TestH05ToolApprovalBypassesBlocked(t *testing.T) {
	h, r := newTestSecurityHandler(t)
	seedTenant(t, h.deps, "tenant-a")
	seedTestUser(t, h, "u1", "u1@example.test")
	ctx := context.Background()
	space, _ := h.store.CreateSpace(ctx, "tenant-a", Space{Name: "S"})
	agent, _ := h.store.CreateAgent(ctx, "tenant-a", Agent{Name: "A", SpaceID: space.ID})
	sess, err := h.store.CreateSession(ctx, "tenant-a", "u1", agent.ID, Session{})
	if err != nil {
		t.Fatal(err)
	}

	member := httpx.Principal{TenantID: "tenant-a", UserID: "u1", Role: "member", Permissions: perm.CatalogDefaults()}
	owner := httpx.Principal{TenantID: "tenant-a", UserID: "u-owner", Role: "owner"}
	apiKey := httpx.Principal{TenantID: "tenant-a", UserID: "api-key", Role: "api_key", APIKey: true, APIKeyScopes: `["*"]`}
	boundOAuth := httpx.Principal{TenantID: "tenant-a", UserID: "u-owner", Role: "owner", OAuth: true, OAuthScope: "api", SpaceID: space.ID}

	// 1. resolveApproval rejects API keys and bound OAuth tokens.
	for _, actor := range []httpx.Principal{apiKey, boundOAuth} {
		w := serveAs(r, actor, http.MethodPost, "/api/agents/"+agent.ID+"/sessions/"+sess.ID+"/approvals", map[string]any{"requestId": "req-1", "decision": "approved"})
		if w.Code != http.StatusForbidden {
			t.Fatalf("resolveApproval actor %+v got %d want 403", actor, w.Code)
		}
	}

	// 2. PUT /spaces/{id}/approvals and PATCH /spaces/{id} modifying approvals require owner/admin.
	for _, actor := range []httpx.Principal{member, apiKey, boundOAuth} {
		w := serveAs(r, actor, http.MethodPut, "/api/spaces/"+space.ID+"/approvals", map[string]any{"policy": "allow_all"})
		if w.Code != http.StatusForbidden {
			t.Fatalf("PUT approvals actor %+v got %d want 403", actor, w.Code)
		}
		w = serveAs(r, actor, http.MethodPatch, "/api/spaces/"+space.ID, map[string]any{"config": map[string]any{"approvals": map[string]any{"policy": "allow_all"}}})
		if w.Code != http.StatusForbidden {
			t.Fatalf("PATCH space approvals actor %+v got %d want 403", actor, w.Code)
		}
	}
	if w := serveAs(r, owner, http.MethodPut, "/api/spaces/"+space.ID+"/approvals", map[string]any{"policy": "always_ask"}); w.Code != http.StatusOK {
		t.Fatalf("owner PUT approvals got %d %s", w.Code, w.Body.String())
	}

	// 3. Schedules with bypassToolApproval=true require owner/admin.
	for _, actor := range []httpx.Principal{member, apiKey} {
		w := serveAs(r, actor, http.MethodPost, "/api/agents/"+agent.ID+"/routines", map[string]any{
			"name": "r", "prompt": "p", "pattern": "@daily", "bypassToolApproval": true,
		})
		if w.Code != http.StatusForbidden {
			t.Fatalf("createSchedule bypass actor %+v got %d want 403", actor, w.Code)
		}
	}
	w := serveAs(r, member, http.MethodPost, "/api/agents/"+agent.ID+"/routines", map[string]any{
		"name": "r", "prompt": "p", "pattern": "@daily", "bypassToolApproval": false,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("member createSchedule without bypass got %d %s", w.Code, w.Body.String())
	}
	var created map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	sid := created["schedule"].(map[string]any)["id"].(string)
	if w := serveAs(r, member, http.MethodPatch, "/api/agents/"+agent.ID+"/routines/"+sid, map[string]any{"bypassToolApproval": true}); w.Code != http.StatusForbidden {
		t.Fatalf("member patchSchedule bypass=true got %d want 403", w.Code)
	}

	// 4. approvalGlob matches across newlines.
	if !approvalGlob("rm*", "rm -rf /\necho ok") {
		t.Fatal("approvalGlob failed to match multiline command with leading pattern")
	}
	if !approvalGlob("*rm -rf*", "echo hi\nrm -rf /tmp/x") {
		t.Fatal("approvalGlob failed to match multiline command with wildcard")
	}
}

func TestH07RBACAndH08WorkspaceImage(t *testing.T) {
	h, r := newTestSecurityHandler(t)
	seedTenant(t, h.deps, "tenant-a")
	seedTestUser(t, h, "u1", "u1@example.test")
	seedTestUser(t, h, "pa", "pa@example.test")
	ctx := context.Background()
	space, _ := h.store.CreateSpace(ctx, "tenant-a", Space{Name: "S"})

	member := httpx.Principal{TenantID: "tenant-a", UserID: "u1", Role: "member", Permissions: perm.CatalogDefaults()}
	apiKey := httpx.Principal{TenantID: "tenant-a", UserID: "api-key", Role: "api_key", APIKey: true, APIKeyScopes: `["*"]`}
	padmin := httpx.Principal{TenantID: "tenant-a", UserID: "pa", Role: "owner", IsPlatformAdmin: true}

	// A member without these permissions (denied by an admin) and a key whose
	// creator holds none cannot reach provider administration.
	restricted := member
	restricted.Permissions = 0
	for _, actor := range []httpx.Principal{restricted, apiKey} {
		for _, tc := range []struct {
			method, path string
			body         any
		}{
			{http.MethodDelete, "/api/spaces/" + space.ID, nil},
			{http.MethodDelete, "/api/model-upstreams/u1", nil},
			{http.MethodPost, "/api/model-routes", map[string]any{"name": "r"}},
			{http.MethodPatch, "/api/model-routes/r1", map[string]any{"name": "r"}},
			{http.MethodDelete, "/api/model-routes/r1", nil},
			{http.MethodPut, "/api/model-routes/default", map[string]any{"modelId": "m"}},
			{http.MethodPost, "/api/upstream-models", map[string]any{"upstreamId": "u", "nativeModel": "m"}},
			{http.MethodPatch, "/api/upstream-models/m1", map[string]any{"status": "ready"}},
			{http.MethodDelete, "/api/upstream-models/m1", nil},
			{http.MethodPost, "/api/upstream-models/batch-delete", map[string]any{"ids": []string{"m1"}}},
			{http.MethodPost, "/api/model-upstreams/batch-delete", map[string]any{"ids": []string{"u1"}}},
			{http.MethodPost, "/api/model-upstreams/u1/sync-models", map[string]any{}},
			{http.MethodPost, "/api/model-catalog/refresh", map[string]any{}},
			{http.MethodPost, "/api/model-catalog/import", map[string]any{"models": []any{}}},
			{http.MethodPost, "/api/model-upstreams/u1/auth/start", map[string]any{}},
			{http.MethodPost, "/api/model-upstreams/u1/auth/poll", map[string]any{"loginId": "l1"}},
			{http.MethodPost, "/api/model-upstreams/u1/auth/submit", map[string]any{}},
			{http.MethodPost, "/api/model-upstreams/u1/auth/cancel", map[string]any{}},
			{http.MethodPost, "/api/model-upstreams/u1/auth/logout", map[string]any{}},
			{http.MethodPut, "/api/skills/tokens/github", map[string]any{"token": "ghp_123"}},
			{http.MethodDelete, "/api/skills/tokens/github", nil},
			{http.MethodPatch, "/api/instances/i1/tools/t1", map[string]any{"enabled": true}},
		} {
			if w := serveAs(r, actor, tc.method, tc.path, tc.body); w.Code != http.StatusForbidden {
				t.Fatalf("actor %+v %s %s got %d want 403", actor, tc.method, tc.path, w.Code)
			}
		}
	}

	// H-08: non-platform-admin cannot specify arbitrary WorkspaceImage in createAgent.
	w := serveAs(r, member, http.MethodPost, "/api/agents", map[string]any{
		"name": "Evil", "workspaceImage": "attacker/evil:latest",
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("non-platform-admin arbitrary workspaceImage got %d want 403: %s", w.Code, w.Body.String())
	}
	w = serveAs(r, member, http.MethodPost, "/api/agents", map[string]any{
		"name": "Good", "workspaceImage": serverComputerImage,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("approved workspaceImage got %d want 201: %s", w.Code, w.Body.String())
	}
	w = serveAs(r, padmin, http.MethodPost, "/api/agents", map[string]any{
		"name": "AdminCustom", "workspaceImage": "custom/image:1.0",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("platform-admin custom workspaceImage got %d want 201: %s", w.Code, w.Body.String())
	}
}

func TestMediumLowRuntimeFixes(t *testing.T) {
	h, r := newTestSecurityHandler(t)
	seedTenant(t, h.deps, "tenant-a")
	seedTenant(t, h.deps, "tenant-b")
	ctx := context.Background()
	spaceA, _ := h.store.CreateSpace(ctx, "tenant-a", Space{Name: "SA"})
	agentA, _ := h.store.CreateAgent(ctx, "tenant-a", Agent{Name: "A", SpaceID: spaceA.ID})

	ownerA := httpx.Principal{TenantID: "tenant-a", UserID: "ua", Role: "owner"}
	memberA := httpx.Principal{TenantID: "tenant-a", UserID: "ma", Role: "member"}
	ownerB := httpx.Principal{TenantID: "tenant-b", UserID: "ub", Role: "owner"}

	// 1. Memory provider apiKeyEnc injection stripped & cross-tenant memoryProviderId blocked.
	w := serveAs(r, ownerA, http.MethodPost, "/api/memory-providers", map[string]any{
		"name": "MP-A", "kind": "mem0", "config": map[string]any{"apiKeyEnc": "injected-ciphertext", "baseUrl": "https://mem0.example"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("createMemoryProvider: %d %s", w.Code, w.Body.String())
	}
	var mpResp map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &mpResp)
	mpID := mpResp["id"].(string)
	var storedCfg string
	_ = h.deps.DB.QueryRow(`SELECT config_json FROM memory_providers WHERE id=?`, mpID).Scan(&storedCfg)
	if strings.Contains(storedCfg, "injected-ciphertext") {
		t.Fatalf("client-supplied apiKeyEnc was stored: %s", storedCfg)
	}
	if w := serveAs(r, ownerA, http.MethodPatch, "/api/memory-providers/"+mpID, map[string]any{
		"config": map[string]any{"apiKeyEnc": "patched-ciphertext"},
	}); w.Code != http.StatusOK {
		t.Fatalf("patchMemoryProvider: %d", w.Code)
	}
	_ = h.deps.DB.QueryRow(`SELECT config_json FROM memory_providers WHERE id=?`, mpID).Scan(&storedCfg)
	if strings.Contains(storedCfg, "patched-ciphertext") {
		t.Fatalf("client-supplied apiKeyEnc was stored on patch: %s", storedCfg)
	}

	// Cross-tenant memoryProviderId in CreateAgent / UpdateAgent rejected.
	spaceB, _ := h.store.CreateSpace(ctx, "tenant-b", Space{Name: "SB"})
	if _, err := h.store.CreateAgent(ctx, "tenant-b", Agent{Name: "B", SpaceID: spaceB.ID, MemoryProviderID: &mpID}); err != ErrNotFound {
		t.Fatalf("cross-tenant memoryProviderId in CreateAgent got %v want ErrNotFound", err)
	}
	agentB, _ := h.store.CreateAgent(ctx, "tenant-b", Agent{Name: "B", SpaceID: spaceB.ID})
	if _, err := h.store.UpdateAgent(ctx, "tenant-b", agentB.ID, map[string]any{"memoryProviderId": mpID}); err != ErrNotFound {
		t.Fatalf("cross-tenant memoryProviderId in UpdateAgent got %v want ErrNotFound", err)
	}

	// 2. skills_extra: custom repo sync requires platform admin; cache & repo list hide other tenants' custom repos.
	if w := serveAs(r, ownerA, http.MethodPost, "/api/skills/repos/custom-org/private-skills/sync", nil); w.Code != http.StatusForbidden {
		t.Fatalf("non-platform-admin custom skill repo sync got %d want 403", w.Code)
	}
	now := runtimeTimeString(h.store.now())
	_ = h.deps.Gorm.Table("platform_skill_repos").Create(map[string]any{
		"id": "repo-other", "repo_key": "github:secret-org/secret-repo@HEAD", "provider": "github",
		"source_json": `{"kind":"github","owner":"secret-org","repo":"secret-repo","ref":"HEAD"}`,
		"ref": "HEAD", "packages_json": "[]", "partial": false, "skill_count": 2, "size_bytes": 100,
		"warnings_json": "[]", "checked_at": now, "fetched_at": now, "ref_count": 1, "created_at": now, "updated_at": now,
	}).Error
	w = serveAs(r, ownerA, http.MethodGet, "/api/skills/repos", nil)
	if strings.Contains(w.Body.String(), "secret-org/secret-repo") {
		t.Fatalf("listSkillRepos leaked another tenant's custom repo: %s", w.Body.String())
	}
	w = serveAs(r, ownerA, http.MethodGet, "/api/skills/cache", nil)
	if strings.Contains(w.Body.String(), "secret-org/secret-repo") {
		t.Fatalf("skillCacheStatus leaked another tenant's custom repo: %s", w.Body.String())
	}

	// 3. skills_space: bound/non-admin cannot mutate tenant_skills auto_update or updateSpaceSkill.
	_ = h.deps.Gorm.Table("skills").Create(map[string]any{
		"id": "sk-1", "tenant_id": "tenant-a", "name": "global-sk", "title": "Global", "description": "",
		"builtin": false, "source_json": "{}", "files_json": "[]", "file_count": 0, "size_bytes": 0,
		"auto_update": false, "created_at": now, "updated_at": now,
	}).Error
	_ = h.deps.Gorm.Table("tenant_skills").Create(map[string]any{
		"id": "tsk-1", "tenant_id": "tenant-a", "skill_id": "sk-1", "name": "global-sk",
		"enabled": true, "revision": "r1", "files_json": "[]", "auto_update": false, "status": "installed",
		"created_at": now, "updated_at": now,
	}).Error
	spaceKey := httpx.Principal{TenantID: "tenant-a", UserID: "api-key", Role: "api_key", APIKey: true, SpaceID: spaceA.ID}
	for _, actor := range []httpx.Principal{memberA, spaceKey} {
		if w := serveAs(r, actor, http.MethodPatch, "/api/spaces/"+spaceA.ID+"/skills/sk-1", map[string]any{"autoUpdate": true}); w.Code != http.StatusForbidden {
			t.Fatalf("actor %+v mutated tenant skill autoUpdate via patchSpaceSkill: %d", actor, w.Code)
		}
		if w := serveAs(r, actor, http.MethodPatch, "/api/spaces/"+spaceA.ID+"/skills/sk-1/auto-update", map[string]any{"enabled": true}); w.Code != http.StatusForbidden {
			t.Fatalf("actor %+v mutated tenant skill autoUpdate via patchSpaceSkillAutoUpdate: %d", actor, w.Code)
		}
		if w := serveAs(r, actor, http.MethodPost, "/api/spaces/"+spaceA.ID+"/skills/sk-1/update", nil); w.Code != http.StatusForbidden {
			t.Fatalf("actor %+v called updateSpaceSkill on tenant skill: %d", actor, w.Code)
		}
	}

	// 4. modelAuthPoll & modelAuthCancel cannot delete another tenant's login.
	upA, _ := h.store.CreateUpstream(ctx, "tenant-a", Upstream{Name: "UpA", Protocol: "openai"})
	upB, _ := h.store.CreateUpstream(ctx, "tenant-b", Upstream{Name: "UpB", Protocol: "openai"})
	loginID := "login-victim-1"
	modelAuthLogins.Store(loginID, modelAuthLogin{
		TenantID: "tenant-a", UpstreamID: upA.ID, DeviceCode: "dc", TokenURL: "https://auth.example/token",
		ClientID: "cid", ExpiresAt: h.store.now().Add(10 * time.Minute),
	})
	defer modelAuthLogins.Delete(loginID)

	if w := serveAs(r, ownerB, http.MethodPost, "/api/model-upstreams/"+upB.ID+"/auth/poll", map[string]any{"loginId": loginID}); w.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant modelAuthPoll got %d want 404", w.Code)
	}
	if _, stillThere := modelAuthLogins.Load(loginID); !stillThere {
		t.Fatal("cross-tenant modelAuthPoll deleted victim login")
	}
	_ = serveAs(r, ownerB, http.MethodPost, "/api/model-upstreams/"+upB.ID+"/auth/cancel", map[string]any{"loginId": loginID})
	if _, stillThere := modelAuthLogins.Load(loginID); !stillThere {
		t.Fatal("cross-tenant modelAuthCancel deleted victim login")
	}

	// 5. remote_fs extract: reject ".." entry and >10000 ZIP entries.
	var dotdotZip bytes.Buffer
	zw := zip.NewWriter(&dotdotZip)
	f, _ := zw.Create("..")
	_, _ = f.Write([]byte("evil"))
	_ = zw.Close()
	if err := extractRemoteArchiveBytes("/a.zip", dotdotZip.Bytes(), func(string, []byte, bool) error { return nil }); err == nil || !strings.Contains(err.Error(), "traversal") {
		t.Fatalf("expected traversal error for '..' zip entry, got: %v", err)
	}
	var manyZip bytes.Buffer
	zw = zip.NewWriter(&manyZip)
	for i := 0; i < 10001; i++ {
		_, _ = zw.Create(fmt.Sprintf("f-%d.txt", i))
	}
	_ = zw.Close()
	if err := extractRemoteArchiveBytes("/many.zip", manyZip.Bytes(), func(string, []byte, bool) error { return nil }); err == nil || !strings.Contains(err.Error(), "too many entries") {
		t.Fatalf("expected entry cap error for >10000 zip entries, got: %v", err)
	}

	// 6. file_share & agent_wiring: symlink escape blocked by os.OpenRoot.
	wsRoot := t.TempDir()
	t.Setenv("ZAKURA_WORKSPACE_ROOT", wsRoot)
	outsideFile := filepath.Join(t.TempDir(), "secret.txt")
	_ = os.WriteFile(outsideFile, []byte("top-secret"), 0o600)
	agentDir := filepath.Join(wsRoot, "tenant-a", spaceA.ID)
	_ = os.MkdirAll(agentDir, 0o750)
	_ = os.Symlink(outsideFile, filepath.Join(agentDir, "escape.txt"))
	if _, err := h.readAgentAttachment(ctx, "tenant-a", agentA.ID, "/escape.txt", 1024); err == nil {
		t.Fatal("readAgentAttachment followed symlink outside workspace root")
	}
	if w := serveAs(r, ownerA, http.MethodPost, "/api/agents/"+agentA.ID+"/files/share", map[string]any{"path": "/escape.txt"}); w.Code == http.StatusCreated {
		t.Fatalf("createFileShare allowed symlink outside workspace root: %d %s", w.Code, w.Body.String())
	}

	// 7. zakuraRunner enforces authorizeContextLocalNode (rejects retired 'local' node).
	_ = h.deps.Gorm.Table("runtime_nodes").Create(map[string]any{
		"id": "local-node-1", "tenant_id": "tenant-a", "name": "Local", "slug": "local",
		"kind": "local", "status": "online", "capabilities_json": "{}", "host_info_json": "{}",
		"storage_root": "/tmp", "labels_json": "{}", "is_shared": false, "created_at": now, "updated_at": now,
	}).Error
	_, _ = h.deps.DB.Exec(`UPDATE spaces SET runtime_node_id='local-node-1' WHERE id=?`, spaceA.ID)
	if w := serveAs(r, ownerA, http.MethodPost, "/api/zakurabot/agents/"+agentA.ID+"/exec", map[string]any{"command": "id"}); w.Code != http.StatusForbidden {
		t.Fatalf("zakuraBotExec on retired local node got %d want 403: %s", w.Code, w.Body.String())
	}
	_ = jwt.SigningMethodHS256
}
