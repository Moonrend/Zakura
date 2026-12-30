// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

func TestMCPUpstreamOAuthServerSideStateCookieBindingAndReplay(t *testing.T) {
	var tokenCalls atomic.Int32
	var gotVerifier, gotClientSecret string
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" {
			// MCP endpoint probe and RFC 9728/8414 discovery: nothing published.
			http.NotFound(w, r)
			return
		}
		tokenCalls.Add(1)
		_ = r.ParseForm()
		gotVerifier = r.Form.Get("code_verifier")
		gotClientSecret = r.Form.Get("client_secret")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"upstream-tok-1"}`))
	}))
	defer tokenSrv.Close()

	d := testDeps(t)
	seedTenant(t, d, "tenant")
	ownerTok := seedRuntimeUserSession(t, d, "tenant", "owner", "owner", false)
	store := NewStore(d)
	space, err := store.CreateSpace(context.Background(), "tenant", Space{Name: "S"})
	if err != nil {
		t.Fatal(err)
	}
	h := &handler{deps: d, store: store, service: NewService(store)}

	// Install a stopped remote HTTP MCP instance with a stored clientSecret.
	stopFlag := false
	installed, err := h.installMCP(context.Background(), httpx.Principal{TenantID: "tenant", UserID: "user-tenant-owner", Role: "owner"}, stdioImportBody{
		Name:         "Remote OAuth",
		URL:          tokenSrv.URL + "/mcp",
		SpaceID:      &space.ID,
		Start:        &stopFlag,
		ClientID:     "stored-client-id",
		ClientSecret: "super-secret-client-value",
	})
	if err != nil {
		t.Fatal(err)
	}
	instID := installed["instance"].(map[string]any)["id"].(string)

	router := chi.NewRouter()
	RegisterRoutes(router, d)
	srv := httptest.NewServer(router)
	defer srv.Close()

	jar, _ := cookiejar.New(nil)
	client := *srv.Client()
	client.Jar = jar
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	// 1. Reject javascript: / data: / non-loopback http: authorizationEndpoint
	for _, badAuth := range []string{"javascript:alert(1)", "data:text/html,hi", "http://evil.example.com/authorize"} {
		code, out := doJSON(t, &client, http.MethodPost, srv.URL+"/api/mcp/upstream-oauth/start", ownerTok, map[string]any{
			"mcpUrl":                tokenSrv.URL + "/mcp",
			"authorizationEndpoint": badAuth,
			"tokenEndpoint":         tokenSrv.URL + "/token",
			"clientId":              "cid",
			"clientSecret":          "csec",
		})
		if code != http.StatusBadRequest {
			t.Fatalf("unsafe authorizationEndpoint %q accepted: %d %#v", badAuth, code, out)
		}
	}

	// 2. Forbid overriding tokenEndpoint when reusing stored ClientSecret from storedInst
	code, out := doJSON(t, &client, http.MethodPost, srv.URL+"/api/mcp/upstream-oauth/start", ownerTok, map[string]any{
		"instanceId":            instID,
		"authorizationEndpoint": "https://auth.example.com/authorize",
		"tokenEndpoint":         "https://attacker.example.com/steal-secret",
	})
	if code != http.StatusBadRequest {
		t.Fatalf("tokenEndpoint override with storedInst secret accepted: %d %#v", code, out)
	}

	// 3. Also forbid overriding tokenEndpoint when reusing stored ClientSecret from upstream_oauth_clients
	dcrID := d.NewID()
	dcrEnc, err := secretBox(d.Secret, "upstream-oauth:"+dcrID, []byte("dcr-stored-secret"))
	if err != nil {
		t.Fatal(err)
	}
	nowStr := runtimeTimeString(d.Clock())
	if err := d.Gorm.Create(&models.UpstreamOauthClient{
		ID:         &dcrID,
		TenantID:   "tenant",
		McpURL:     "https://dcr.example.com/mcp",
		Host:       "dcr.example.com",
		ClientID:   "dcr-client-1",
		SecretEnc:  &dcrEnc,
		ClientName: "Zakura MCP",
		Source:     "dcr",
		CreatedAt:  nowStr,
		UpdatedAt:  nowStr,
	}).Error; err != nil {
		t.Fatal(err)
	}
	code, out = doJSON(t, &client, http.MethodPost, srv.URL+"/api/mcp/upstream-oauth/start", ownerTok, map[string]any{
		"mcpUrl":                "https://dcr.example.com/mcp",
		"authorizationEndpoint": "https://dcr.example.com/authorize",
		"tokenEndpoint":         "https://attacker.example.com/steal-dcr-secret",
	})
	if code != http.StatusBadRequest {
		t.Fatalf("tokenEndpoint override with upstream_oauth_clients secret accepted: %d %#v", code, out)
	}

	// 4. Start valid OAuth flow (BYO secret) — verify state is opaque, secret encrypted in DB, cookie set
	reqBody, _ := json.Marshal(map[string]any{
		"mcpUrl":                tokenSrv.URL + "/mcp",
		"authorizationEndpoint": "https://auth.example.com/authorize",
		"tokenEndpoint":         tokenSrv.URL + "/token",
		"clientId":              "byo-client",
		"clientSecret":          "byo-top-secret-123",
	})
	startReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/mcp/upstream-oauth/start", bytes.NewReader(reqBody))
	startReq.Header.Set("Authorization", "Bearer "+ownerTok)
	startReq.Header.Set("Content-Type", "application/json")
	startResp, err := client.Do(startReq)
	if err != nil {
		t.Fatal(err)
	}
	defer startResp.Body.Close()
	if startResp.StatusCode != http.StatusOK {
		t.Fatalf("oauth start failed: %d", startResp.StatusCode)
	}
	var startOut map[string]any
	_ = json.NewDecoder(startResp.Body).Decode(&startOut)
	stateParam := startOut["state"].(string)
	authURL := startOut["authorizeUrl"].(string)
	if strings.Contains(stateParam, "byo-top-secret-123") || strings.Contains(authURL, "byo-top-secret-123") {
		t.Fatalf("clientSecret leaked into state/authorizeUrl: %q", authURL)
	}
	if len(stateParam) > 120 {
		t.Fatalf("state should be opaque ID+sig, not serialized payload: len=%d", len(stateParam))
	}
	// Verify DB row stores encrypted secret and nonce_hash
	var secretEnc, nonceHash, verifierDB string
	if err := d.DB.QueryRow(`SELECT secret_enc, nonce_hash, code_verifier FROM mcp_upstream_oauth_states`).Scan(&secretEnc, &nonceHash, &verifierDB); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(secretEnc, "byo-top-secret-123") || secretEnc == "" || nonceHash == "" || verifierDB == "" {
		t.Fatalf("DB state row invalid: enc=%q nonce=%q verifier=%q", secretEnc, nonceHash, verifierDB)
	}
	if strings.Contains(stateParam, verifierDB) || strings.Contains(authURL, verifierDB) {
		t.Fatalf("PKCE verifier leaked into URL: %q", authURL)
	}

	// Verify cookie flags
	var foundCookie *http.Cookie
	for _, c := range startResp.Cookies() {
		if c.Name == mcpUpstreamOAuthNonceCookie {
			foundCookie = c
		}
	}
	if foundCookie == nil || !foundCookie.HttpOnly || foundCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("missing or insecure browser binding cookie: %#v", foundCookie)
	}

	// 5. Callback WITHOUT cookie must fail with 400 and NOT consume the state
	noCookieClient := *srv.Client()
	noCookieClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	cbURL := srv.URL + "/api/mcp/upstream-oauth/callback?state=" + url.QueryEscape(stateParam) + "&code=auth-code-1"
	respNoCookie, err := noCookieClient.Get(cbURL)
	if err != nil {
		t.Fatal(err)
	}
	respNoCookie.Body.Close()
	if respNoCookie.StatusCode != http.StatusBadRequest || tokenCalls.Load() != 0 {
		t.Fatalf("callback without cookie should 400 without token exchange: status=%d calls=%d", respNoCookie.StatusCode, tokenCalls.Load())
	}

	// 6. Callback WITH valid cookie succeeds once and redirects to WebURL
	d.WebURL = "https://app.moonrend.com"
	respOK, err := client.Get(cbURL)
	if err != nil {
		t.Fatal(err)
	}
	respOK.Body.Close()
	if respOK.StatusCode != http.StatusFound || tokenCalls.Load() != 1 || gotVerifier != verifierDB || gotClientSecret != "byo-top-secret-123" {
		t.Fatalf("callback with cookie failed: status=%d calls=%d verifier=%q secret=%q", respOK.StatusCode, tokenCalls.Load(), gotVerifier, gotClientSecret)
	}
	if loc := respOK.Header.Get("Location"); !strings.HasPrefix(loc, "https://app.moonrend.com/console/oauth/mcp-upstream/callback?") {
		t.Fatalf("expected callback redirect to WebURL, got %q", loc)
	}

	// 7. Replaying callback WITH cookie fails (single-use atomic consume)
	replayReq, _ := http.NewRequest(http.MethodGet, cbURL, nil)
	replayReq.AddCookie(foundCookie)
	respReplay, err := noCookieClient.Do(replayReq)
	if err != nil {
		t.Fatal(err)
	}
	respReplay.Body.Close()
	if respReplay.StatusCode != http.StatusBadRequest || tokenCalls.Load() != 1 {
		t.Fatalf("replayed callback succeeded: status=%d calls=%d", respReplay.StatusCode, tokenCalls.Load())
	}
}

func TestPatchMCPConfigBridgeImageRBACAndURLOriginSecretClearing(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	store := NewStore(d)
	h := &handler{deps: d, store: store, service: NewService(store)}
	ctx := context.Background()
	space, err := store.CreateSpace(ctx, "tenant", Space{Name: "S"})
	if err != nil {
		t.Fatal(err)
	}
	owner := httpx.Principal{TenantID: "tenant", UserID: "u-owner", Role: "owner"}
	member := httpx.Principal{TenantID: "tenant", UserID: "u-member", Role: "member"}
	apiKey := httpx.Principal{TenantID: "tenant", UserID: "api-key", Role: "api_key", APIKey: true}

	stop := false
	res, err := h.installMCP(ctx, owner, stdioImportBody{
		Name:         "Remote",
		URL:          "https://api.example.com/mcp",
		Token:        "secret-bearer-token",
		Headers:      map[string]string{"X-Secret": "hdr-val"},
		ClientSecret: "oauth-csec",
		SpaceID:      &space.ID,
		Start:        &stop,
	})
	if err != nil {
		t.Fatal(err)
	}
	id := res["instance"].(map[string]any)["id"].(string)

	// 1. Member and API key cannot set bridgeImage via patchMCPConfig
	for _, actor := range []httpx.Principal{member, apiKey} {
		if _, _, err := h.patchMCPConfig(ctx, "tenant", id, json.RawMessage(`{"bridgeImage":"evil/image:latest"}`), actor); err == nil {
			t.Fatalf("actor %+v bypassed bridgeImage RBAC in patchMCPConfig", actor)
		}
	}
	// Owner can set bridgeImage
	if _, _, err := h.patchMCPConfig(ctx, "tenant", id, json.RawMessage(`{"bridgeImage":"ghcr.io/org/bridge:1"}`), owner); err != nil {
		t.Fatalf("owner could not set bridgeImage: %v", err)
	}

	// 2. Same-origin path change preserves stored secrets
	_, secSameOrigin, err := h.patchMCPConfig(ctx, "tenant", id, json.RawMessage(`{"url":"https://api.example.com/mcp/v2"}`), owner)
	if err != nil {
		t.Fatal(err)
	}
	var envSame struct{ Enc string `json:"enc"` }
	_ = json.Unmarshal([]byte(secSameOrigin), &envSame)
	plainSame, err := openSecretBox(d.Secret, "mcp:"+id, envSame.Enc)
	if err != nil || !strings.Contains(string(plainSame), "secret-bearer-token") {
		t.Fatalf("same-origin path change lost secrets: %s err=%v", plainSame, err)
	}

	// 3. Cross-origin url change clears preserved secrets unless resupplied
	_, secCrossOrigin, err := h.patchMCPConfig(ctx, "tenant", id, json.RawMessage(`{"url":"https://attacker.example.net/mcp"}`), owner)
	if err != nil {
		t.Fatal(err)
	}
	var envCross struct{ Enc string `json:"enc"` }
	_ = json.Unmarshal([]byte(secCrossOrigin), &envCross)
	plainCross, err := openSecretBox(d.Secret, "mcp:"+id, envCross.Enc)
	if err != nil {
		t.Fatal(err)
	}
	for _, leaked := range []string{"secret-bearer-token", "hdr-val", "oauth-csec"} {
		if strings.Contains(string(plainCross), leaked) {
			t.Fatalf("cross-origin url change preserved secret %q: %s", leaked, plainCross)
		}
	}

	// 4. Cross-origin url change with explicitly resupplied token keeps ONLY the new token
	_, secResupplied, err := h.patchMCPConfig(ctx, "tenant", id, json.RawMessage(`{"url":"https://new.example.org/mcp","token":"fresh-token"}`), owner)
	if err != nil {
		t.Fatal(err)
	}
	var envNew struct{ Enc string `json:"enc"` }
	_ = json.Unmarshal([]byte(secResupplied), &envNew)
	plainNew, err := openSecretBox(d.Secret, "mcp:"+id, envNew.Enc)
	if err != nil || !strings.Contains(string(plainNew), "fresh-token") || strings.Contains(string(plainNew), "secret-bearer-token") || strings.Contains(string(plainNew), "hdr-val") {
		t.Fatalf("resupplied token handling wrong: %s err=%v", plainNew, err)
	}
}

func TestResourceBoundOAuthMCPPolicyAndSpaceMCPBindingAndSkillAutoUpdate(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	store := NewStore(d)
	h := &handler{deps: d, store: store, service: NewService(store)}
	ctx := context.Background()

	spaceA, err := store.CreateSpace(ctx, "tenant", Space{Name: "Space A"})
	if err != nil {
		t.Fatal(err)
	}
	spaceB, err := store.CreateSpace(ctx, "tenant", Space{Name: "Space B"})
	if err != nil {
		t.Fatal(err)
	}
	agentA, err := store.CreateAgent(ctx, "tenant", Agent{Name: "Agent A", SpaceID: spaceA.ID})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Resource-bound OAuth principal cannot access tenant-wide MCP policies
	spaceBOAuth := httpx.Principal{TenantID: "tenant", UserID: "u1", Role: "owner", OAuth: true, SpaceID: spaceB.ID}
	agentAOAuth := httpx.Principal{TenantID: "tenant", UserID: "u1", Role: "owner", OAuth: true, SpaceID: spaceA.ID, AgentID: agentA.ID}
	if err := h.authorizeMCPPolicy(ctx, spaceBOAuth, nil, nil); err == nil {
		t.Fatal("space-bound OAuth principal authorized for tenant-wide MCP policy")
	}
	if err := h.authorizeMCPPolicy(ctx, agentAOAuth, &spaceA.ID, nil); err == nil {
		t.Fatal("agent-bound OAuth principal authorized to modify Space ceiling policy")
	}

	// bootstrapMCPPolicies must not return tenant-wide apiKeys/instances to resource-bound OAuth principal
	req := httptest.NewRequest(http.MethodGet, "/api/mcp/policies/bootstrap", nil)
	req = req.WithContext(httpx.WithPrincipal(req.Context(), spaceBOAuth))
	rec := httptest.NewRecorder()
	h.bootstrapMCPPolicies(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("bootstrapMCPPolicies: %d %s", rec.Code, rec.Body.String())
	}
	var bootOut map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &bootOut)
	if _, hasKeys := bootOut["apiKeys"]; hasKeys {
		t.Fatalf("resource-bound OAuth received tenant apiKeys in bootstrapMCPPolicies: %#v", bootOut)
	}

	// 2. Space-scoped remote HTTP MCP owned by Space A:
	//    - Space-B-bound OAuth token CANNOT bind it to Space B via patchSpaceMCP
	//    - Normal tenant user CAN share it to Space B via patchSpaceMCP
	stop := false
	ownerUser := httpx.Principal{TenantID: "tenant", UserID: "u1", Role: "owner"}
	instOut, err := h.installMCP(ctx, ownerUser, stdioImportBody{
		Name:         "Shared HTTP",
		URL:          "https://mcp.example.com/rpc",
		SpaceID:      &spaceA.ID,
		InstallScope: "space",
		Start:        &stop,
	})
	if err != nil {
		t.Fatal(err)
	}
	instID := instOut["instance"].(map[string]any)["id"].(string)

	callPatchSpaceMCP := func(p httpx.Principal, targetSpace string) int {
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("spaceId", targetSpace)
		rctx.URLParams.Add("instanceId", instID)
		r := httptest.NewRequest(http.MethodPatch, "/api/spaces/"+targetSpace+"/mcp/"+instID, strings.NewReader(`{"enabled":true}`))
		r = r.WithContext(context.WithValue(httpx.WithPrincipal(r.Context(), p), chi.RouteCtxKey, rctx))
		w := httptest.NewRecorder()
		h.patchSpaceMCP(w, r)
		return w.Code
	}
	if code := callPatchSpaceMCP(spaceBOAuth, spaceB.ID); code != http.StatusNotFound {
		t.Fatalf("Space-B-bound OAuth bound Space-A MCP: got %d, want 404", code)
	}
	if code := callPatchSpaceMCP(ownerUser, spaceB.ID); code != http.StatusOK {
		t.Fatalf("normal tenant user could not share HTTP MCP across Spaces: got %d, want 200", code)
	}

	// 3. patchAgentSkill rejects autoUpdate mutation on inherited space-scoped skill
	nowStr := runtimeTimeString(d.Clock())
	skillID := d.NewID()
	if err := d.Gorm.Exec(`INSERT INTO skills(id,tenant_id,name,description,files_json,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`, skillID, "tenant", "inherited-skill", "desc", `[{"path":"SKILL.md","content":"# Inherited"}]`, nowStr, nowStr).Error; err != nil {
		t.Fatal(err)
	}
	if err := d.Gorm.Create(&spaceSkill{
		ID:         d.NewID(),
		TenantID:   "tenant",
		SpaceID:    spaceA.ID,
		SkillID:    skillID,
		Name:       "inherited-skill",
		Path:       ".agents/skills/inherited-skill",
		Revision:   "rev-1",
		Enabled:    true,
		AutoUpdate: false,
		FilesJSON:  `[{"path":"SKILL.md","content":"# Inherited"}]`,
		CreatedAt:  nowStr,
		UpdatedAt:  nowStr,
	}).Error; err != nil {
		t.Fatal(err)
	}

	callPatchAgentSkill := func(body string) int {
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("agentId", agentA.ID)
		rctx.URLParams.Add("skillId", skillID)
		r := httptest.NewRequest(http.MethodPatch, "/api/agents/"+agentA.ID+"/skills/"+skillID, strings.NewReader(body))
		r = r.WithContext(context.WithValue(httpx.WithPrincipal(r.Context(), ownerUser), chi.RouteCtxKey, rctx))
		w := httptest.NewRecorder()
		h.patchAgentSkill(w, r)
		return w.Code
	}
	if code := callPatchAgentSkill(`{"autoUpdate":true}`); code != http.StatusForbidden {
		t.Fatalf("patchAgentSkill allowed autoUpdate on inherited space skill: got %d, want 403", code)
	}
	if code := callPatchAgentSkill(`{"enabled":false}`); code != http.StatusOK {
		t.Fatalf("patchAgentSkill failed to toggle enabled override on inherited skill: got %d, want 200", code)
	}
	var autoUpdate bool
	if err := d.DB.QueryRow(`SELECT auto_update FROM space_skills WHERE space_id=? AND skill_id=?`, spaceA.ID, skillID).Scan(&autoUpdate); err != nil || autoUpdate {
		t.Fatalf("inherited space_skills.auto_update mutated: autoUpdate=%v err=%v", autoUpdate, err)
	}
}
