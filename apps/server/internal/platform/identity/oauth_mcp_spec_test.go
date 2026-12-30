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

// Protected resources SHOULD NOT advertise offline_access (SEP-2207).
func TestProtectedResourceMetadataOmitsOfflineAccess(t *testing.T) {
	deps := testDeps(t)
	r := chi.NewRouter()
	identity.RegisterRoutes(r, deps)
	resp := call(t, r, http.MethodGet, "/.well-known/oauth-protected-resource/mcp/spaces/demo", nil, "")
	if resp.Code != http.StatusOK {
		t.Fatalf("PRM: %d", resp.Code)
	}
	var prm struct {
		Resource        string   `json:"resource"`
		ScopesSupported []string `json:"scopes_supported"`
	}
	decode(t, resp, &prm)
	if prm.Resource != deps.PublicURL+"/mcp/spaces/demo" || slices.Contains(prm.ScopesSupported, "offline_access") || !slices.Contains(prm.ScopesSupported, "mcp") {
		t.Fatalf("PRM contract: %+v", prm)
	}
}
