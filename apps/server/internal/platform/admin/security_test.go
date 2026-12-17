package admin

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/identity"
	"github.com/go-chi/chi/v5"
)

func TestAdminRejectsOAuthAndAPIKeyAndRevokesOAuthRefreshTokens(t *testing.T) {
	a := infraTestRoutes(t)
	nowClock := time.Now().UTC()
	a.d.Clock = func() time.Time { return nowClock }
	r := chi.NewRouter()
	identity.RegisterRoutes(r, a.d)
	RegisterRoutes(r, a.d)

	// Setup platform admin.
	setupRaw, _ := json.Marshal(map[string]any{
		"adminEmail": "root@example.com", "adminPassword": "root-password-123", "tenantName": "Root Team",
	})
	setupReq := httptest.NewRequest(http.MethodPost, "/api/setup", bytes.NewReader(setupRaw))
	setupReq.Header.Set("Content-Type", "application/json")
	setupRR := httptest.NewRecorder()
	r.ServeHTTP(setupRR, setupReq)
	if setupRR.Code != http.StatusOK {
		t.Fatalf("setup: %d %s", setupRR.Code, setupRR.Body.String())
	}
	var setupBody struct{ Session string }
	_ = json.Unmarshal(setupRR.Body.Bytes(), &setupBody)

	var adminID, tenantID string
	_ = a.d.DB.QueryRow(`SELECT u.id,m.tenant_id FROM users u JOIN tenant_memberships m ON m.user_id=u.id WHERE u.email='root@example.com'`).Scan(&adminID, &tenantID)

	// Mint an `api`-scoped OAuth token for the platform admin via EdDSA (supported by httpx.AuthenticateOAuthAccess).
	seed := sha256.Sum256(append(append([]byte{}, a.d.Secret...), []byte("zakura-oauth-eddsa-v1")...))
	_ = seed
	// Better: mint a real API key and test OAuth via full consent flow!
	regReq := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(`{"redirect_uris":["http://localhost/cb"],"token_endpoint_auth_method":"none","scope":"mcp api"}`))
	regReq.Header.Set("Content-Type", "application/json")
	regRR := httptest.NewRecorder()
	r.ServeHTTP(regRR, regReq)
	var client struct{ ClientID string `json:"client_id"` }
	_ = json.Unmarshal(regRR.Body.Bytes(), &client)

	verifier := "admin-oauth-security-test-verifier-long-enough"
	sum := sha256.Sum256([]byte(verifier))
	_ = sum
	now := a.d.Clock().UTC().Format(time.RFC3339Nano)
	rawKey := "zak_admin-test-key"
	keyHash := sha256.Sum256([]byte(rawKey))
	_, _ = a.d.DB.Exec(`INSERT INTO api_keys(id,tenant_id,name,key_prefix,key_hash,scopes,created_at) VALUES('ak-1',?,'k','zak_adm',?,'["*"]',?)`, tenantID, hex.EncodeToString(keyHash[:]), now)

	// API key rejected on /api/admin/stats.
	apiKeyReq := httptest.NewRequest(http.MethodGet, "/api/admin/stats", nil)
	apiKeyReq.Header.Set("Authorization", "Bearer "+rawKey)
	apiKeyRR := httptest.NewRecorder()
	r.ServeHTTP(apiKeyRR, apiKeyReq)
	if apiKeyRR.Code != http.StatusForbidden {
		t.Fatalf("API key allowed on /api/admin/stats: %d %s", apiKeyRR.Code, apiKeyRR.Body.String())
	}

	// OAuth token for platform admin rejected on /api/admin/stats.
	oauthTok := mintAdminOAuthToken(t, r, setupBody.Session, client.ClientID, verifier)
	oauthReq := httptest.NewRequest(http.MethodGet, "/api/admin/stats", nil)
	oauthReq.Header.Set("Authorization", "Bearer "+oauthTok)
	oauthRR := httptest.NewRecorder()
	r.ServeHTTP(oauthRR, oauthReq)
	if oauthRR.Code != http.StatusForbidden {
		t.Fatalf("OAuth token allowed on /api/admin/stats: %d %s", oauthRR.Code, oauthRR.Body.String())
	}

	// Create a second user via admin API (reject >72 byte password first).
	longBody, _ := json.Marshal(map[string]any{"email": "target@example.com", "password": strings.Repeat("x", 73)})
	longReq := httptest.NewRequest(http.MethodPost, "/api/admin/users", bytes.NewReader(longBody))
	longReq.Header.Set("Content-Type", "application/json")
	longReq.Header.Set("Authorization", "Bearer "+setupBody.Session)
	longRR := httptest.NewRecorder()
	r.ServeHTTP(longRR, longReq)
	if longRR.Code != http.StatusBadRequest {
		t.Fatalf("admin createUser accepted 73-byte password: %d", longRR.Code)
	}

	createBody, _ := json.Marshal(map[string]any{"email": "target@example.com", "password": "target-password-123"})
	createReq := httptest.NewRequest(http.MethodPost, "/api/admin/users", bytes.NewReader(createBody))
	createReq.Header.Set("Content-Type", "application/json")
	createReq.Header.Set("Authorization", "Bearer "+setupBody.Session)
	createRR := httptest.NewRecorder()
	r.ServeHTTP(createRR, createReq)
	if createRR.Code != http.StatusCreated {
		t.Fatalf("createUser: %d %s", createRR.Code, createRR.Body.String())
	}
	var created struct {
		User   struct{ ID string }
		Tenant struct{ ID string }
	}
	_ = json.Unmarshal(createRR.Body.Bytes(), &created)

	insertRT := func(id, userID, tid string) {
		_, err := a.d.DB.Exec(`INSERT INTO oauth_refresh_tokens(id,family_id,token_hash,client_id,user_id,tenant_id,scope,expires_at,created_at) VALUES(?,?,?,?,?,?,'api',?,?)`, id, id, "hash-"+id, client.ClientID, userID, tid, a.d.Clock().Add(time.Hour).Format(time.RFC3339Nano), now)
		if err != nil {
			t.Fatal(err)
		}
	}
	countActiveRT := func(id string) int {
		var n int
		_ = a.d.DB.QueryRow(`SELECT COUNT(*) FROM oauth_refresh_tokens WHERE id=? AND revoked_at IS NULL`, id).Scan(&n)
		return n
	}

	// Admin password reset revokes oauth_refresh_tokens.
	insertRT("rt-pw", created.User.ID, created.Tenant.ID)
	patchReq := httptest.NewRequest(http.MethodPatch, "/api/admin/users/"+created.User.ID, strings.NewReader(`{"password":"new-target-password-123"}`))
	patchReq.Header.Set("Content-Type", "application/json")
	patchReq.Header.Set("Authorization", "Bearer "+setupBody.Session)
	patchRR := httptest.NewRecorder()
	r.ServeHTTP(patchRR, patchReq)
	if patchRR.Code != http.StatusOK || countActiveRT("rt-pw") != 0 {
		t.Fatalf("admin password reset did not revoke refresh token: code=%d active=%d", patchRR.Code, countActiveRT("rt-pw"))
	}

	// Admin tenant suspend revokes oauth_refresh_tokens.
	insertRT("rt-tenant", created.User.ID, created.Tenant.ID)
	suspTenantReq := httptest.NewRequest(http.MethodPost, "/api/admin/tenants/"+created.Tenant.ID+"/suspend", strings.NewReader(`{"reason":"test"}`))
	suspTenantReq.Header.Set("Content-Type", "application/json")
	suspTenantReq.Header.Set("Authorization", "Bearer "+setupBody.Session)
	suspTenantRR := httptest.NewRecorder()
	r.ServeHTTP(suspTenantRR, suspTenantReq)
	if suspTenantRR.Code != http.StatusOK || countActiveRT("rt-tenant") != 0 {
		t.Fatalf("admin tenant suspend did not revoke refresh token: code=%d active=%d", suspTenantRR.Code, countActiveRT("rt-tenant"))
	}
}

func mintAdminOAuthToken(t *testing.T, r http.Handler, session, clientID, verifier string) string {
	t.Helper()
	sum := sha256.Sum256([]byte(verifier))
	rawChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
	body, _ := json.Marshal(map[string]any{
		"clientId": clientID, "redirectUri": "http://localhost/cb", "scope": "mcp api",
		"codeChallenge": rawChallenge, "codeChallengeMethod": "S256", "approved": true,
	})
	cReq := httptest.NewRequest(http.MethodPost, "/api/oauth/consent", bytes.NewReader(body))
	cReq.Header.Set("Content-Type", "application/json")
	cReq.Header.Set("Authorization", "Bearer "+session)
	cRR := httptest.NewRecorder()
	r.ServeHTTP(cRR, cReq)
	if cRR.Code != http.StatusOK {
		t.Fatalf("consent: %d %s", cRR.Code, cRR.Body.String())
	}
	var cb struct{ RedirectURL string `json:"redirectUrl"` }
	_ = json.Unmarshal(cRR.Body.Bytes(), &cb)
	code := cb.RedirectURL[strings.Index(cb.RedirectURL, "code=")+5:]
	if idx := strings.IndexByte(code, '&'); idx >= 0 {
		code = code[:idx]
	}
	tReq := httptest.NewRequest(http.MethodPost, "/token", strings.NewReader("grant_type=authorization_code&client_id="+clientID+"&code="+code+"&redirect_uri=http%3A%2F%2Flocalhost%2Fcb&code_verifier="+verifier))
	tReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tRR := httptest.NewRecorder()
	r.ServeHTTP(tRR, tReq)
	if tRR.Code != http.StatusOK {
		t.Fatalf("token: %d %s", tRR.Code, tRR.Body.String())
	}
	var out struct{ AccessToken string `json:"access_token"` }
	_ = json.Unmarshal(tRR.Body.Bytes(), &out)
	return out.AccessToken
}
