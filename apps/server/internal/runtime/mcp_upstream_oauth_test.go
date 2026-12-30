// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

func TestParseBearerChallenge(t *testing.T) {
	got := parseBearerChallenge(`Bearer error="insufficient_scope", scope="files:read files:write", resource_metadata="https://mcp.example.com/.well-known/oauth-protected-resource", error_description="needs \"write\""`)
	if got["scope"] != "files:read files:write" || got["resource_metadata"] != "https://mcp.example.com/.well-known/oauth-protected-resource" || got["error"] != "insufficient_scope" || got["error_description"] != `needs "write"` {
		t.Fatalf("parsed: %#v", got)
	}
	got = parseBearerChallenge(`Basic realm="x", Bearer realm=mcp, scope=mcp`)
	if got["realm"] != "mcp" || got["scope"] != "mcp" {
		t.Fatalf("second challenge: %#v", got)
	}
	if len(parseBearerChallenge(`Basic realm="bearer"`)) != 0 {
		t.Fatal("non-Bearer challenge parsed")
	}
}

func TestMCPResourceIndicatorRules(t *testing.T) {
	endpoint, _ := url.Parse("https://MCP.example.com/server/mcp/")
	if got := mcpCanonicalResource(endpoint); got != "https://mcp.example.com/server/mcp" {
		t.Fatalf("canonical: %q", got)
	}
	for resource, ok := range map[string]bool{
		"https://mcp.example.com/server/mcp": true,
		"https://mcp.example.com/server":     true,
		"https://mcp.example.com":            true,
		"https://mcp.example.com/serv":       false,
		"https://other.example.com/server":   false,
		"http://mcp.example.com/server":      false,
		"https://mcp.example.com/server#x":   false,
	} {
		if mcpResourceCovers(resource, endpoint) != ok {
			t.Fatalf("covers(%q) != %v", resource, ok)
		}
	}
}

type fakeMCPAuthServer struct {
	*httptest.Server
	mu            sync.Mutex
	issuer        string // overrides the issuer in AS metadata
	prmResource   string // overrides the PRM resource
	cimd          bool
	registrations []map[string]any
	tokenForms    []url.Values
}

func newFakeMCPAuthServer(t *testing.T) *fakeMCPAuthServer {
	f := &fakeMCPAuthServer{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		base := f.URL
		switch {
		case r.URL.Path == "/mcp":
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+base+`/meta/prm", scope="files:read"`)
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Path == "/meta/prm":
			resource := base + "/mcp"
			if f.prmResource != "" {
				resource = f.prmResource
			}
			httpx.JSON(w, 200, map[string]any{"resource": resource, "authorization_servers": []string{base + "/tenant1"}, "scopes_supported": []string{"files:read", "files:write"}})
		case r.URL.Path == "/.well-known/oauth-authorization-server/tenant1":
			issuer := base + "/tenant1"
			if f.issuer != "" {
				issuer = f.issuer
			}
			httpx.JSON(w, 200, map[string]any{"issuer": issuer, "authorization_endpoint": base + "/tenant1/authorize", "token_endpoint": base + "/tenant1/token", "registration_endpoint": base + "/tenant1/register", "authorization_response_iss_parameter_supported": true, "client_id_metadata_document_supported": f.cimd})
		case r.URL.Path == "/tenant1/register":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.registrations = append(f.registrations, body)
			httpx.JSON(w, 201, map[string]any{"client_id": "dcr-1"})
		case r.URL.Path == "/tenant1/token":
			_ = r.ParseForm()
			f.tokenForms = append(f.tokenForms, r.PostForm)
			httpx.JSON(w, 200, map[string]any{"access_token": "upstream-token", "token_type": "Bearer"})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func TestMCPUpstreamOAuthDiscoveryResourceScopeAndRegistration(t *testing.T) {
	f := newFakeMCPAuthServer(t)
	h := mcpTestHandler(t)
	seedTenant(t, h.deps, "tenant")
	p := httpx.Principal{TenantID: "tenant", UserID: "user-tenant-owner", Role: "owner"}
	prepared, code, err := h.prepareMCPUpstreamOAuth(context.Background(), p, mcpOAuthStartInput{MCPURL: f.URL + "/mcp", Scope: "profile"})
	if err != nil {
		t.Fatalf("prepare: %d %v", code, err)
	}
	authorize, _ := url.Parse(prepared.AuthorizeURL)
	q := authorize.Query()
	if authorize.Path != "/tenant1/authorize" || q.Get("resource") != f.URL+"/mcp" || q.Get("scope") != "profile files:read" || q.Get("client_id") != "dcr-1" || prepared.ClientSource != "dcr" {
		t.Fatalf("authorization request: %s (source %s)", prepared.AuthorizeURL, prepared.ClientSource)
	}
	f.mu.Lock()
	if len(f.registrations) != 1 || f.registrations[0]["application_type"] != "web" {
		t.Fatalf("dynamic registration metadata: %#v", f.registrations)
	}
	f.mu.Unlock()

	callback := func(state string, extra url.Values) *httptest.ResponseRecorder {
		q := url.Values{"state": {state}}
		for k, v := range extra {
			q[k] = v
		}
		rec := httptest.NewRecorder()
		h.mcpOAuthCallback(rec, httptest.NewRequest(http.MethodGet, "/api/mcp/upstream-oauth/callback?"+q.Encode(), nil))
		return rec
	}
	location := func(rec *httptest.ResponseRecorder) url.Values {
		u, _ := url.Parse(rec.Header().Get("Location"))
		return u.Query()
	}

	// A mismatched iss is rejected before the code (or the error fields) are used.
	rec := callback(prepared.State, url.Values{"code": {"c1"}, "iss": {"https://attacker.example"}, "error": {"access_denied"}, "error_description": {"phish"}})
	if out := location(rec); rec.Code != http.StatusFound || out.Get("ok") != "0" || !strings.Contains(out.Get("error"), "RFC 9207") || strings.Contains(out.Get("error"), "phish") {
		t.Fatalf("iss mismatch: %d %v", rec.Code, location(rec))
	}
	// The server advertises iss support, so a response without it is rejected.
	prepared, _, _ = h.prepareMCPUpstreamOAuth(context.Background(), p, mcpOAuthStartInput{MCPURL: f.URL + "/mcp"})
	if out := location(callback(prepared.State, url.Values{"code": {"c2"}})); out.Get("ok") != "0" || !strings.Contains(out.Get("error"), "iss") {
		t.Fatalf("missing iss accepted: %v", out)
	}
	f.mu.Lock()
	if len(f.tokenForms) != 0 {
		t.Fatalf("rejected responses reached the token endpoint: %v", f.tokenForms)
	}
	f.mu.Unlock()

	prepared, _, _ = h.prepareMCPUpstreamOAuth(context.Background(), p, mcpOAuthStartInput{MCPURL: f.URL + "/mcp"})
	if out := location(callback(prepared.State, url.Values{"code": {"c3"}, "iss": {f.URL + "/tenant1"}})); out.Get("ok") != "1" {
		t.Fatalf("valid callback: %v", out)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.tokenForms) != 1 || f.tokenForms[0].Get("resource") != f.URL+"/mcp" || f.tokenForms[0].Get("code") != "c3" {
		t.Fatalf("token request must carry the resource indicator: %v", f.tokenForms)
	}
}

func TestMCPUpstreamOAuthRejectsMismatchedMetadata(t *testing.T) {
	p := httpx.Principal{TenantID: "tenant", UserID: "user-tenant-owner", Role: "owner"}
	f := newFakeMCPAuthServer(t)
	h := mcpTestHandler(t)
	seedTenant(t, h.deps, "tenant")
	f.issuer = "https://honest.example"
	if _, code, err := h.prepareMCPUpstreamOAuth(context.Background(), p, mcpOAuthStartInput{MCPURL: f.URL + "/mcp"}); err == nil || code != http.StatusBadGateway || !strings.Contains(err.Error(), "issuer") {
		t.Fatalf("issuer mismatch accepted: %d %v", code, err)
	}
	f.issuer = ""
	f.prmResource = "https://other.example/mcp"
	if _, code, err := h.prepareMCPUpstreamOAuth(context.Background(), p, mcpOAuthStartInput{MCPURL: f.URL + "/mcp"}); err == nil || code != http.StatusBadGateway || !strings.Contains(err.Error(), "RFC 9728") {
		t.Fatalf("protected resource mismatch accepted: %d %v", code, err)
	}
}

func TestMCPUpstreamOAuthPrefersClientIDMetadataDocument(t *testing.T) {
	f := newFakeMCPAuthServer(t)
	f.cimd = true
	h := mcpTestHandler(t)
	seedTenant(t, h.deps, "tenant")
	h.deps.PublicURL = "https://zakura.example"
	prepared, _, err := h.prepareMCPUpstreamOAuth(context.Background(), httpx.Principal{TenantID: "tenant", UserID: "user-tenant-owner", Role: "owner"}, mcpOAuthStartInput{MCPURL: f.URL + "/mcp"})
	authorize, _ := url.Parse(prepared.AuthorizeURL)
	want := "https://zakura.example" + mcpClientMetadataPath
	if err != nil || authorize.Query().Get("client_id") != want || prepared.ClientSource != "cimd" || len(f.registrations) != 0 {
		t.Fatalf("CIMD client: %s %v registrations=%d", prepared.AuthorizeURL, err, len(f.registrations))
	}
	rec := httptest.NewRecorder()
	h.mcpClientMetadataDocument(rec, httptest.NewRequest(http.MethodGet, mcpClientMetadataPath, nil))
	var doc map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &doc)
	uris, _ := doc["redirect_uris"].([]any)
	if rec.Code != 200 || doc["client_id"] != want || len(uris) != 1 || uris[0] != "https://zakura.example/api/mcp/upstream-oauth/callback" || doc["token_endpoint_auth_method"] != "none" {
		t.Fatalf("client metadata document: %d %s", rec.Code, rec.Body.String())
	}
	h.deps.PublicURL = "http://localhost:8080"
	rec = httptest.NewRecorder()
	h.mcpClientMetadataDocument(rec, httptest.NewRequest(http.MethodGet, mcpClientMetadataPath, nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("non-HTTPS deployments must not publish a client ID document: %d", rec.Code)
	}
}

func TestMCPUpstreamOAuthReRegistersWhenAuthorizationServerChanged(t *testing.T) {
	p := httpx.Principal{TenantID: "tenant", UserID: "user-tenant-owner", Role: "owner"}
	h := mcpTestHandler(t)
	seedTenant(t, h.deps, "tenant")
	for _, tc := range []struct {
		name          string
		registration  func(base string) string
		wantClient    string
		registrations int
	}{
		{"same server reuses", func(base string) string { return base + "/tenant1/register" }, "saved-client", 0},
		{"different server re-registers", func(string) string { return "https://old-as.example/register" }, "dcr-1", 1},
	} {
		f := newFakeMCPAuthServer(t)
		id, now, reg := h.deps.NewID(), runtimeTimeString(h.deps.Clock()), tc.registration(f.URL)
		if err := h.deps.Gorm.Create(&models.UpstreamOauthClient{ID: &id, TenantID: "tenant", McpURL: f.URL + "/mcp", Host: strings.TrimPrefix(f.URL, "http://"), ClientID: "saved-client", ClientName: "Zakura MCP", Source: "dcr", RegistrationEndpoint: &reg, CreatedAt: now, UpdatedAt: now}).Error; err != nil {
			t.Fatal(err)
		}
		prepared, _, err := h.prepareMCPUpstreamOAuth(context.Background(), p, mcpOAuthStartInput{MCPURL: f.URL + "/mcp"})
		authorize, _ := url.Parse(prepared.AuthorizeURL)
		if err != nil || authorize.Query().Get("client_id") != tc.wantClient || len(f.registrations) != tc.registrations {
			t.Fatalf("%s: client=%q registrations=%d err=%v", tc.name, authorize.Query().Get("client_id"), len(f.registrations), err)
		}
	}
}
