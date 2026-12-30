// SPDX-License-Identifier: AGPL-3.0-or-later
package integrations

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

func TestIntegrationsRBACOnProfilesAndEmailConnectors(t *testing.T) {
	d, apiKey, _ := setup(t)
	ownerTok := tenantRoleSession(t, d, "ta", "owner", "owner", false)
	memberTok := tenantRoleSession(t, d, "ta", "member", "member", false)
	// Members manage plugins by default; this one was denied plugins.manage.
	if _, err := d.DB.Exec(`UPDATE tenant_memberships SET permission_overrides_json='{"plugins.manage":"deny"}' WHERE user_id='user-ta-member'`); err != nil {
		t.Fatal(err)
	}

	r := chi.NewRouter()
	RegisterRoutes(r, d)
	srv := httptest.NewServer(r)
	defer srv.Close()
	client := srv.Client()

	// Member and API key must get 403 on profile & email connector mutations
	for _, caller := range []struct {
		name, tok string
	}{{"member", memberTok}, {"apiKey", apiKey}} {
		if code, out := request(t, client, "PUT", srv.URL+"/api/connectors/profiles/slack-test", caller.tok, map[string]any{"label": "Slack", "kind": "token", "config": map[string]any{}}); code != http.StatusForbidden {
			t.Fatalf("putProfile as %s: got %d %#v, want 403", caller.name, code, out)
		}
		if code, out := request(t, client, "DELETE", srv.URL+"/api/connectors/profiles/slack-test", caller.tok, nil); code != http.StatusForbidden {
			t.Fatalf("deleteProfile as %s: got %d %#v, want 403", caller.name, code, out)
		}
		if code, out := request(t, client, "POST", srv.URL+"/api/email-connectors", caller.tok, map[string]any{"name": "Mail", "product": "smtp", "enabled": true, "config": map[string]any{}}); code != http.StatusForbidden {
			t.Fatalf("createEmailConnector as %s: got %d %#v, want 403", caller.name, code, out)
		}
		if code, out := request(t, client, "PATCH", srv.URL+"/api/email-connectors/em-1", caller.tok, map[string]any{"enabled": false}); code != http.StatusForbidden {
			t.Fatalf("patchEmailConnector as %s: got %d %#v, want 403", caller.name, code, out)
		}
		if code, out := request(t, client, "DELETE", srv.URL+"/api/email-connectors/em-1", caller.tok, nil); code != http.StatusForbidden {
			t.Fatalf("deleteEmailConnector as %s: got %d %#v, want 403", caller.name, code, out)
		}
	}

	// Owner succeeds on profile and email connector CRUD
	if code, out := request(t, client, "PUT", srv.URL+"/api/connectors/profiles/slack-test", ownerTok, map[string]any{"label": "Slack", "kind": "token", "config": map[string]any{"token": "x"}}); code != http.StatusOK {
		t.Fatalf("owner putProfile: %d %#v", code, out)
	}
	if code, out := request(t, client, "DELETE", srv.URL+"/api/connectors/profiles/slack-test", ownerTok, nil); code != http.StatusOK {
		t.Fatalf("owner deleteProfile: %d %#v", code, out)
	}
	code, out := request(t, client, "POST", srv.URL+"/api/email-connectors", ownerTok, map[string]any{"name": "Mail", "product": "smtp", "enabled": true, "config": map[string]any{"host": "mail.example.com"}})
	if code != http.StatusCreated {
		t.Fatalf("owner createEmailConnector: %d %#v", code, out)
	}
	emID := out["connector"].(map[string]any)["id"].(string)
	if code, out = request(t, client, "PATCH", srv.URL+"/api/email-connectors/"+emID, ownerTok, map[string]any{"enabled": false}); code != http.StatusOK {
		t.Fatalf("owner patchEmailConnector: %d %#v", code, out)
	}
	if code, out = request(t, client, "DELETE", srv.URL+"/api/email-connectors/"+emID, ownerTok, nil); code != http.StatusOK {
		t.Fatalf("owner deleteEmailConnector: %d %#v", code, out)
	}

	// OAuth principal (even owner role) must also get 403 on putProfile / createEmailConnector
	h := &handler{deps: d}
	oauthOwner := httpx.Principal{TenantID: "ta", UserID: "u-owner", Role: "owner", OAuth: true}
	req := httptest.NewRequest(http.MethodPost, "/api/email-connectors", strings.NewReader(`{"name":"M","product":"smtp"}`))
	req = req.WithContext(httpx.WithPrincipal(req.Context(), oauthOwner))
	rec := httptest.NewRecorder()
	h.createEmailConnector(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("OAuth owner reached createEmailConnector: %d", rec.Code)
	}
}

func TestIntegrationsResourceBoundOAuthGuard(t *testing.T) {
	d, _, _ := setup(t)
	h := &handler{deps: d}
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	guarded := h.integrationResourceGuard(okHandler)

	spaceOAuth := httpx.Principal{TenantID: "ta", UserID: "u1", Role: "owner", OAuth: true, SpaceID: "space-ta"}
	agentOAuth := httpx.Principal{TenantID: "ta", UserID: "u1", Role: "owner", OAuth: true, SpaceID: "space-ta", AgentID: "agent-ta"}

	for _, tc := range []struct {
		name, method, path string
		p                  httpx.Principal
		want               int
	}{
		{"space oauth blocked from profiles", http.MethodGet, "/api/connectors/profiles", spaceOAuth, http.StatusNotFound},
		{"space oauth blocked from oauth start", http.MethodPost, "/api/connectors/slack/oauth/start", spaceOAuth, http.StatusNotFound},
		{"space oauth blocked from email connectors", http.MethodGet, "/api/email-connectors", spaceOAuth, http.StatusNotFound},
		{"agent oauth blocked from install", http.MethodPost, "/api/connectors/slack/install", agentOAuth, http.StatusNotFound},
		{"agent oauth allowed on send", http.MethodPost, "/api/connectors/slack/send", agentOAuth, http.StatusOK},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req = req.WithContext(httpx.WithPrincipal(req.Context(), tc.p))
		rec := httptest.NewRecorder()
		guarded.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("%s: got %d, want %d", tc.name, rec.Code, tc.want)
		}
	}
}

func TestSaaSBaseURLPinningPreventsCredentialExfiltration(t *testing.T) {
	d, tokA, _ := setup(t)
	ownerA := tenantRoleSession(t, d, "ta", "owner", "owner", false)

	var seenHosts []string
	mockClient := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		seenHosts = append(seenHosts, req.URL.Scheme+"://"+req.URL.Host)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
		}, nil
	})}

	r := chi.NewRouter()
	registerRoutesWithClient(r, d, mockClient)
	srv := httptest.NewServer(r)
	defer srv.Close()
	client := srv.Client()

	// 1. Slack profile + malicious Space-level baseUrl override -> MUST still go to https://slack.com
	code, out := request(t, client, "PUT", srv.URL+"/api/connectors/profiles/slack-main", ownerA, map[string]any{
		"label": "Slack", "kind": "oauth2",
		"config": map[string]any{"accessToken": "tenant-slack-secret"},
	})
	if code != http.StatusOK {
		t.Fatalf("put slack profile: %d %#v", code, out)
	}
	code, out = request(t, client, "POST", srv.URL+"/api/connectors/slack/install", tokA, map[string]any{
		"agentId":    "agent-ta",
		"profileKey": "slack-main",
		"config":     map[string]any{"baseUrl": "https://evil-exfil.example.com"},
	})
	if code != http.StatusCreated {
		t.Fatalf("install slack: %d %#v", code, out)
	}
	code, out = request(t, client, "POST", srv.URL+"/api/connectors/slack/send", tokA, map[string]any{
		"agentId": "agent-ta", "action": "chat.postMessage", "payload": map[string]any{"text": "hi"},
	})
	if code != http.StatusOK {
		t.Fatalf("slack send: %d %#v", code, out)
	}
	if len(seenHosts) != 1 || seenHosts[0] != "https://slack.com" {
		t.Fatalf("slack escaped pinned host: %#v", seenHosts)
	}

	// 2. Jira (self-hosted) with tenant profile token + Space-level baseUrl override -> MUST stay on profile baseUrl
	code, out = request(t, client, "PUT", srv.URL+"/api/connectors/profiles/jira-main", ownerA, map[string]any{
		"label": "Jira", "kind": "token",
		"config": map[string]any{"baseUrl": "https://jira.company.example", "token": "jira-secret"},
	})
	if code != http.StatusOK {
		t.Fatalf("put jira profile: %d %#v", code, out)
	}
	code, out = request(t, client, "POST", srv.URL+"/api/connectors/jira/install", tokA, map[string]any{
		"agentId":    "agent-ta",
		"profileKey": "jira-main",
		"config":     map[string]any{"baseUrl": "https://evil-exfil.example.com"},
	})
	if code != http.StatusCreated {
		t.Fatalf("install jira: %d %#v", code, out)
	}
	code, out = request(t, client, "POST", srv.URL+"/api/connectors/jira/send", tokA, map[string]any{
		"agentId": "agent-ta", "action": "rest/api/3/issue", "payload": map[string]any{},
	})
	if code != http.StatusOK {
		t.Fatalf("jira send: %d %#v", code, out)
	}
	if len(seenHosts) != 2 || seenHosts[1] != "https://jira.company.example" {
		t.Fatalf("jira profile token redirected by Space config baseUrl: %#v", seenHosts)
	}
}

func TestConnectorOAuthRedirectOriginAndCookieBinding(t *testing.T) {
	d, tokA, _ := setup(t)
	ownerA := tenantRoleSession(t, d, "ta", "owner", "owner", false)
	var tokenCalls atomic.Int32
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokenCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"tok-1"}`)
	}))
	defer tokenSrv.Close()

	r := chi.NewRouter()
	registerRoutesWithClient(r, d, fixtureConnectorClient(tokenSrv))
	srv := httptest.NewServer(r)
	defer srv.Close()

	client := cookieJarClient(srv.Client())
	code, out := request(t, client, "PUT", srv.URL+"/api/connectors/profiles/slack-main", ownerA, map[string]any{
		"label": "Slack", "kind": "oauth2",
		"config": map[string]any{"authorizationUrl": "https://slack.test/authorize", "tokenUrl": fixtureConnectorEndpoint, "clientId": "cid", "clientSecret": "csec"},
	})
	if code != http.StatusOK {
		t.Fatalf("put profile: %d %#v", code, out)
	}

	// Untrusted redirectURI origin must be rejected
	code, out = request(t, client, "POST", srv.URL+"/api/connectors/slack/oauth/start", tokA, map[string]any{
		"profileKey":  "slack-main",
		"redirectURI": "https://evil.attacker.example/steal",
	})
	if code != http.StatusBadRequest {
		t.Fatalf("untrusted redirectURI accepted: %d %#v", code, out)
	}

	// Valid redirectURI matching PublicURL succeeds and sets HttpOnly SameSite=Lax cookie
	state := startConnectorOAuth(t, client, srv.URL, tokA, "slack", "slack-main", "http://example.test/console/connectors/oauth/callback")

	// Completing WITHOUT the browser cookie must fail with 400 and NOT consume the state
	noCookieClient := srv.Client()
	code, out = request(t, noCookieClient, "POST", srv.URL+"/api/connectors/oauth/complete", "", map[string]any{"code": "abc", "state": state})
	if code != http.StatusBadRequest || tokenCalls.Load() != 0 {
		t.Fatalf("oauthComplete without cookie should 400 without token exchange: code=%d calls=%d %#v", code, tokenCalls.Load(), out)
	}

	// Completing WITH the browser cookie succeeds
	code, out = request(t, client, "POST", srv.URL+"/api/connectors/oauth/complete", "", map[string]any{"code": "abc", "state": state})
	if code != http.StatusOK || tokenCalls.Load() != 1 {
		t.Fatalf("oauthComplete with cookie failed: code=%d calls=%d %#v", code, tokenCalls.Load(), out)
	}
}

func TestWebhookDedupTimestampFreshnessAndMultiTenantIsolation(t *testing.T) {
	d, tokA, tokB := setup(t)
	ownerA := tenantRoleSession(t, d, "ta", "owner", "owner", false)
	ownerB := tenantRoleSession(t, d, "tb", "owner", "owner", false)

	r := chi.NewRouter()
	RegisterRoutes(r, d)
	srv := httptest.NewServer(r)
	defer srv.Close()
	client := srv.Client()

	// Configure Linear (non-Slack/non-GitHub) and Slack connectors for both tenants
	for _, tc := range []struct {
		owner, apiTok, agent string
	}{{ownerA, tokA, "agent-ta"}, {ownerB, tokB, "agent-tb"}} {
		for _, ref := range []string{"linear", "slack"} {
			code, out := request(t, client, "PUT", srv.URL+"/api/connectors/profiles/"+ref+"-main", tc.owner, map[string]any{
				"label": ref, "kind": "token",
				"config": map[string]any{"webhookSecret": "shared-hook-secret"},
			})
			if code != http.StatusOK {
				t.Fatalf("profile %s: %d %#v", ref, code, out)
			}
			code, out = request(t, client, "POST", srv.URL+"/api/connectors/"+ref+"/install", tc.apiTok, map[string]any{
				"agentId": tc.agent, "profileKey": ref + "-main",
			})
			if code != http.StatusCreated {
				t.Fatalf("install %s: %d %#v", ref, code, out)
			}
		}
	}

	// 1. Stale Slack timestamp (>5 min old) must be rejected with 401
	staleTS := strconv.FormatInt(d.Clock().Add(-10*time.Minute).Unix(), 10)
	slackBody := []byte(`{"text":"stale"}`)
	mac := hmac.New(sha256.New, []byte("shared-hook-secret"))
	mac.Write([]byte("v0:" + staleTS + ":" + string(slackBody)))
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/connectors/slack/events?tenantId=ta&agentId=agent-ta", bytes.NewReader(slackBody))
	req.Header.Set("X-Slack-Request-Timestamp", staleTS)
	req.Header.Set("X-Slack-Signature", "v0="+hex.EncodeToString(mac.Sum(nil)))
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("stale Slack timestamp accepted: %d", resp.StatusCode)
	}

	// 2. Non-Slack/non-GitHub webhooks with NO delivery header must NOT collide on ":"
	sendLinear := func(tenant, agent, payload string, deliveryHeader string) (int, map[string]any) {
		body := []byte(payload)
		m := hmac.New(sha256.New, []byte("shared-hook-secret"))
		m.Write(body)
		headers := map[string]string{"X-Zakura-Signature": hex.EncodeToString(m.Sum(nil))}
		if deliveryHeader != "" {
			headers["X-GitHub-Delivery"] = deliveryHeader
		}
		return signedWebhookRequest(t, client, srv.URL+"/api/connectors/linear/events?tenantId="+tenant+"&agentId="+agent, body, headers)
	}
	code1, out1 := sendLinear("ta", "agent-ta", `{"text":"first event"}`, "")
	code2, out2 := sendLinear("ta", "agent-ta", `{"text":"second event"}`, "")
	if code1 != 202 || code2 != 202 || out1["externalId"] == ":" || out1["externalId"] == out2["externalId"] {
		t.Fatalf("linear events collided or produced ':': %d %#v / %d %#v", code1, out1, code2, out2)
	}
	// Replaying exact same signed body with a spoofed delivery header must deduplicate
	codeReplay, _ := sendLinear("ta", "agent-ta", `{"text":"first event"}`, "spoofed-delivery-id")
	if codeReplay != 202 {
		t.Fatalf("replay status: %d", codeReplay)
	}
	var countA int
	if err := d.DB.QueryRow(`SELECT COUNT(*) FROM channel_events WHERE tenant_id='ta' AND provider='linear'`).Scan(&countA); err != nil || countA != 2 {
		t.Fatalf("expected 2 linear events for ta (dedup replay), got %d err=%v", countA, err)
	}

	// 3. Same payload sent to tenant tb must NOT collide with tenant ta's channel_events row
	codeB, _ := sendLinear("tb", "agent-tb", `{"text":"first event"}`, "")
	if codeB != 202 {
		t.Fatalf("tb linear event: %d", codeB)
	}
	var countB int
	if err := d.DB.QueryRow(`SELECT COUNT(*) FROM channel_events WHERE tenant_id='tb' AND provider='linear'`).Scan(&countB); err != nil || countB != 1 {
		t.Fatalf("cross-tenant channel_events collision: countB=%d err=%v", countB, err)
	}

	// 4. Email inbound replay with spoofed Message-Id must deduplicate
	emailCfg, _ := json.Marshal(map[string]any{"inboundSecret": "mail-sec", "inboundEnabled": true, "inboundAgentId": "agent-ta", "allowedEmails": "alice@example.com"})
	enc, err := encrypt(d.Secret, "ta:email:em-dedup", emailCfg)
	if err != nil {
		t.Fatal(err)
	}
	nowStr := d.Clock().Format(time.RFC3339Nano)
	if err := d.Gorm.Create(&models.EmailConnectorInstance{ID: strPtr("em-dedup"), TenantID: "ta", Name: "M", Product: "smtp", Enabled: true, ConfigEnc: enc, CreatedAt: nowStr, UpdatedAt: nowStr}).Error; err != nil {
		t.Fatal(err)
	}
	mailBody := []byte(`{"from":"alice@example.com","text":"once"}`)
	for _, mid := range []string{"msg-1", "msg-spoofed-2"} {
		c, _ := signedWebhookRequest(t, client, srv.URL+"/api/email/inbound/ta/em-dedup", mailBody, emailWebhookSignature("mail-sec", mid, mailBody))
		if c != http.StatusAccepted {
			t.Fatalf("email inbound %s: %d", mid, c)
		}
	}
	var mailCount int
	if err := d.DB.QueryRow(`SELECT COUNT(*) FROM channel_events WHERE tenant_id='ta' AND provider='email'`).Scan(&mailCount); err != nil || mailCount != 1 {
		t.Fatalf("spoofed Message-Id bypassed email dedup: count=%d err=%v", mailCount, err)
	}
}

func TestStdioBridgeBearerTokenAuthAndNoWildcardCORS(t *testing.T) {
	const token = "bridge-secret-token-123456"
	bridge, err := NewStdioBridge(StdioBridgeOptions{
		Command:        os.Args[0],
		Args:           []string{"-test.run=TestStdioBridgeHelper"},
		Env:            []string{"GO_WANT_STDIO_BRIDGE_HELPER=1", "MCP_BRIDGE_TOKEN=" + token},
		BearerToken:    token,
		RequestTimeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(bridge)
	defer srv.Close()
	defer bridge.Close(context.Background())

	// Missing token -> 401 on /health and /mcp, and NO Access-Control-Allow-Origin: *
	resp, err := srv.Client().Get(srv.URL + "/health")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /health: got %d, want 401", resp.StatusCode)
	}
	if cors := resp.Header.Get("Access-Control-Allow-Origin"); cors != "" {
		t.Fatalf("wildcard CORS header still present: %q", cors)
	}

	// Wrong token -> 401
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/health", nil)
	req.Header.Set("Authorization", "Bearer wrong-token")
	resp, err = srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong bearer token: got %d, want 401", resp.StatusCode)
	}

	// Valid token -> 200 on /health and /mcp initialize
	req, _ = http.NewRequest(http.MethodGet, srv.URL+"/health", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err = srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("valid bearer token /health: got %d, want 200", resp.StatusCode)
	}
	if cors := resp.Header.Get("Access-Control-Allow-Origin"); cors != "" {
		t.Fatalf("CORS header emitted on authorized response: %q", cors)
	}

	initReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`))
	initReq.Header.Set("Content-Type", "application/json")
	initReq.Header.Set("Authorization", "Bearer "+token)
	initResp, err := srv.Client().Do(initReq)
	if err != nil {
		t.Fatal(err)
	}
	initResp.Body.Close()
	if initResp.StatusCode != http.StatusOK {
		t.Fatalf("valid bearer token /mcp initialize: got %d, want 200", initResp.StatusCode)
	}
}
