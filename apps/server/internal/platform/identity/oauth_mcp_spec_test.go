package identity_test

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/url"
	"slices"
	"testing"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/identity"
	"github.com/go-chi/chi/v5"
)

// RFC 9207 as profiled by MCP 2026-07-28: metadata advertises
// authorization_response_iss_parameter_supported, so every authorization
// response must carry iss, including native-app (custom scheme) redirects.
func TestOAuthAuthorizationResponseAlwaysCarriesIssuer(t *testing.T) {
	deps := testDeps(t)
	r := chi.NewRouter()
	identity.RegisterRoutes(r, deps)
	session := setupUser(t, r, "iss@example.com", "Issuer Team")
	const redirectURI = "cursor://anysphere.cursor-retrieval/oauth/callback"
	registered := call(t, r, http.MethodPost, "/oauth/register", map[string]any{"redirect_uris": []string{redirectURI}, "token_endpoint_auth_method": "none"}, "")
	if registered.Code != http.StatusCreated {
		t.Fatalf("register native client: %d %s", registered.Code, registered.Body.String())
	}
	var client struct {
		ClientID string `json:"client_id"`
	}
	decode(t, registered, &client)
	sum := sha256.Sum256([]byte("native-client-pkce-verifier-with-enough-entropy"))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	for _, approved := range []bool{true, false} {
		consent := call(t, r, http.MethodPost, "/api/oauth/consent", map[string]any{"client_id": client.ClientID, "redirect_uri": redirectURI, "scope": "openid", "code_challenge": challenge, "code_challenge_method": "S256", "state": "s1", "approved": approved}, session)
		if consent.Code != http.StatusOK {
			t.Fatalf("consent approved=%v: %d %s", approved, consent.Code, consent.Body.String())
		}
		var body struct {
			Redirect string `json:"redirect"`
		}
		decode(t, consent, &body)
		redirect, err := url.Parse(body.Redirect)
		if err != nil || redirect.Scheme != "cursor" || redirect.Query().Get("iss") != deps.PublicURL || redirect.Query().Get("state") != "s1" {
			t.Fatalf("approved=%v redirect lacks iss: %q", approved, body.Redirect)
		}
	}
}

func TestMCPProtectedResourceScopes(t *testing.T) {
	deps := testDeps(t)
	r := chi.NewRouter()
	identity.RegisterRoutes(r, deps)
	var prm struct {
		Resource        string   `json:"resource"`
		ScopesSupported []string `json:"scopes_supported"`
	}
	for _, path := range []string{"", "/mcp", "/mcp/spaces/demo", "/mcp/agents/demo"} {
		resp := call(t, r, http.MethodGet, "/.well-known/oauth-protected-resource"+path, nil, "")
		decode(t, resp, &prm)
		if resp.Code != http.StatusOK || prm.Resource != deps.PublicURL+path || !slices.Equal(prm.ScopesSupported, []string{"mcp"}) {
			t.Errorf("%q protected resource: %d %+v", path, resp.Code, prm)
		}
	}
	decode(t, call(t, r, http.MethodGet, "/.well-known/oauth-authorization-server", nil, ""), &prm)
	if !slices.Contains(prm.ScopesSupported, "api") || !slices.Contains(prm.ScopesSupported, "openid") {
		t.Fatalf("issuer lost non-MCP scopes: %v", prm.ScopesSupported)
	}
}

func TestMCPConsentWithCachedDiscoveryScopes(t *testing.T) {
	rig := newOAuthSpaceRig(t)
	root := rig.d.PublicURL + "/mcp"
	const oldScopes = "mcp api openid email profile"
	const allowed = "mcp openid email profile"
	sum := sha256.Sum256([]byte("resource-bound-pkce-verifier-for-tests"))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	preview := func(resource, scope string, want int) string {
		t.Helper()
		query := url.Values{"client_id": {rig.client}, "redirect_uri": {"http://localhost/callback"}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}, "scope": {scope}, "resource": {resource}}
		res := call(t, rig.r, http.MethodGet, "/api/oauth/authorize-info?"+query.Encode(), nil, "")
		var info struct{ Scope, Error string }
		decode(t, res, &info)
		if res.Code != want || (want == 400 && info.Error != "invalid_scope") {
			t.Fatalf("preview %q %q: %d %s", resource, scope, res.Code, res.Body)
		}
		return info.Scope
	}
	preview(root, "api", 400)
	preview("", oldScopes, 400)
	preview("https://other.example/mcp", oldScopes, 400)
	for _, resource := range []string{root, root + "/spaces/own", root + "/agents/own-agent"} {
		if scope := preview(resource, oldScopes, 200); scope != allowed {
			t.Fatalf("unexpected consent scope %q", scope)
		}
	}
	body := map[string]any{"client_id": rig.client, "redirect_uri": "http://localhost/callback", "code_challenge": challenge, "code_challenge_method": "S256", "resource": root, "spaceId": "own", "scope": oldScopes}
	if res := call(t, rig.r, http.MethodPost, "/api/oauth/consent", body, rig.session); res.Code != 400 {
		t.Fatalf("consent accepted unauthorized api scope: %d", res.Code)
	}
	body["scope"] = preview(root, oldScopes, 200)
	res := call(t, rig.r, http.MethodPost, "/api/oauth/consent", body, rig.session)
	var result struct{ Redirect string }
	decode(t, res, &result)
	u, err := url.Parse(result.Redirect)
	if res.Code != 200 || err != nil || u.Query().Get("code") == "" {
		t.Fatalf("consent: %d %s", res.Code, res.Body)
	}
	access, refresh, claims := oauthSpaceTokens(t, rig.exchange(u.Query().Get("code"), root))
	_, _, renewed := oauthSpaceTokens(t, rig.refresh(refresh, root))
	if claims["scope"] != allowed || renewed["scope"] != allowed || claims["spaceId"] != "own" || renewed["aud"] != root {
		t.Fatal("exchange or refresh changed the approved grant")
	}
	if call(t, rig.r, http.MethodGet, "/api/me", nil, access).Code != http.StatusForbidden || call(t, rig.r, http.MethodGet, "/mcp/probe", nil, access).Code != http.StatusOK {
		t.Fatal("incorrect MCP/API access boundary")
	}
}
