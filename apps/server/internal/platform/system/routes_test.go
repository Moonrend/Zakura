package system

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	platformdb "github.com/Moonrend/Zakura/apps/server/internal/platform/db"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/migrations"
	"github.com/go-chi/chi/v5"
)

func systemTestDeps(t *testing.T) (*appdeps.Dependencies, *routes) {
	t.Helper()
	c, err := platformdb.Open(context.Background(), "file:"+filepath.Join(t.TempDir(), "system.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.DB.Close() })
	if err := migrations.Apply(context.Background(), c.DB, c.Dialect, c.Rebind); err != nil {
		t.Fatal(err)
	}
	gdb, err := c.Gorm()
	if err != nil {
		t.Fatal(err)
	}
	var seq atomic.Int64
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	d := &appdeps.Dependencies{
		DB:          c.DB,
		Gorm:        gdb,
		Dialect:     c.Dialect,
		Rebind:      c.Rebind,
		Clock:       func() time.Time { return now },
		NewID:       func() string { return fmt.Sprintf("%026d", seq.Add(1)) },
		Secret:      []byte("0123456789abcdef0123456789abcdef"),
		PublicURL:   "https://api.example",
		WebURL:      "https://web.example",
		Edition:     "self-hosted",
		MultiTenant: true,
	}
	nowStr := now.Format(time.RFC3339Nano)
	_, _ = d.DB.Exec(`INSERT INTO tenants(id,slug,name,is_default,onboarding_completed,onboarding_steps,status,created_at,updated_at) VALUES('t1','t1','T1',1,0,'{}','active',?,?)`, nowStr, nowStr)
	_, _ = d.DB.Exec(`INSERT INTO users(id,email,is_platform_admin,status,created_at,updated_at) VALUES('u-admin','admin@example.com',1,'active',?,?)`, nowStr, nowStr)
	_, _ = d.DB.Exec(`INSERT INTO users(id,email,is_platform_admin,status,created_at,updated_at) VALUES('u-owner','owner@example.com',0,'active',?,?)`, nowStr, nowStr)
	_, _ = d.DB.Exec(`INSERT INTO users(id,email,is_platform_admin,status,created_at,updated_at) VALUES('u-member','member@example.com',0,'active',?,?)`, nowStr, nowStr)
	_, _ = d.DB.Exec(`INSERT INTO tenant_memberships(id,tenant_id,user_id,role,status,created_at,updated_at) VALUES('m1','t1','u-admin','owner','active',?,?)`, nowStr, nowStr)
	_, _ = d.DB.Exec(`INSERT INTO tenant_memberships(id,tenant_id,user_id,role,status,created_at,updated_at) VALUES('m2','t1','u-owner','owner','active',?,?)`, nowStr, nowStr)
	_, _ = d.DB.Exec(`INSERT INTO tenant_memberships(id,tenant_id,user_id,role,status,created_at,updated_at) VALUES('m3','t1','u-member','member','active',?,?)`, nowStr, nowStr)
	return d, &routes{d: d}
}

func callWithPrincipal(t *testing.T, fn http.HandlerFunc, method, path string, body any, p httpx.Principal, params map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	ctx := httpx.WithPrincipal(req.Context(), p)
	if len(params) > 0 {
		rctx := chi.NewRouteContext()
		for k, v := range params {
			rctx.URLParams.Add(k, v)
		}
		ctx = context.WithValue(ctx, chi.RouteCtxKey, rctx)
	}
	rr := httptest.NewRecorder()
	fn(rr, req.WithContext(ctx))
	return rr
}

func TestC07_TransactionalEmailRBACBaseURLTokenClearingAndSSRF(t *testing.T) {
	d, h := systemTestDeps(t)
	owner := httpx.Principal{UserID: "u-owner", TenantID: "t1", Role: "owner"}
	platformAdmin := httpx.Principal{UserID: "u-admin", TenantID: "t1", Role: "owner", IsPlatformAdmin: true}
	oauthAdmin := httpx.Principal{UserID: "u-admin", TenantID: "t1", Role: "owner", IsPlatformAdmin: true, OAuth: true}

	// In multi-tenant mode, tenant owner (not platform admin) MUST be denied (403).
	if rr := callWithPrincipal(t, h.getEmailSettings, http.MethodGet, "/api/settings/email/transactional", nil, owner, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("tenant owner accessed global email settings in multi-tenant mode: %d", rr.Code)
	}
	// OAuth token MUST be denied (403) even for platform admin.
	if rr := callWithPrincipal(t, h.putEmailSettings, http.MethodPut, "/api/settings/email/transactional", map[string]any{"enabled": true}, oauthAdmin, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("OAuth token mutated email settings: %d", rr.Code)
	}

	// Reject non-HTTPS or private BaseURL in multi-tenant mode.
	for _, badURL := range []string{"http://mail.example.com", "https://127.0.0.1:8080", "https://169.254.169.254", "https://metadata.google.internal"} {
		rr := callWithPrincipal(t, h.putEmailSettings, http.MethodPut, "/api/settings/email/transactional", map[string]any{
			"enabled": true, "fromEmail": "no-reply@example.com", "baseUrl": badURL, "apiToken": "secret-token",
		}, platformAdmin, nil)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("unsafe email baseUrl %q accepted: %d %s", badURL, rr.Code, rr.Body.String())
		}
	}

	// Valid HTTPS save stores encrypted token.
	ok := callWithPrincipal(t, h.putEmailSettings, http.MethodPut, "/api/settings/email/transactional", map[string]any{
		"enabled": true, "fromEmail": "no-reply@example.com", "baseUrl": "https://mail.example.com", "apiToken": "secret-token-1",
	}, platformAdmin, nil)
	if ok.Code != http.StatusOK || !strings.Contains(ok.Body.String(), `"hasApiToken":true`) {
		t.Fatalf("save valid email settings: %d %s", ok.Code, ok.Body.String())
	}

	// Changing BaseURL without providing a new apiToken MUST clear APITokenEnc!
	changed := callWithPrincipal(t, h.putEmailSettings, http.MethodPut, "/api/settings/email/transactional", map[string]any{
		"baseUrl": "https://other-mail.example.com",
	}, platformAdmin, nil)
	if changed.Code != http.StatusOK || !strings.Contains(changed.Body.String(), `"hasApiToken":false`) {
		t.Fatalf("changing baseUrl did not clear stored apiToken: %d %s", changed.Code, changed.Body.String())
	}

	// Dial-time IP check blocks private IP resolution & disables redirects.
	d.ResolveIPs = func(context.Context, string) ([]net.IP, error) { return []net.IP{net.ParseIP("169.254.169.254")}, nil }
	client := h.emailHTTPClient()
	tr := client.Transport.(*http.Transport)
	if tr.Proxy != nil || tr.DialContext == nil || client.CheckRedirect == nil {
		t.Fatal("email HTTP client missing SSRF transport hardening")
	}
	if _, err := tr.DialContext(context.Background(), "tcp", "rebind.example.com:443"); err == nil {
		t.Fatal("email HTTP client dialed metadata IP")
	}
}

func TestH07_C06_APIKeysOnboardingSettingsAndMetricsRBAC(t *testing.T) {
	d, h := systemTestDeps(t)
	owner := httpx.Principal{UserID: "u-owner", TenantID: "t1", Role: "owner"}
	member := httpx.Principal{UserID: "u-member", TenantID: "t1", Role: "member"}
	oauthOwner := httpx.Principal{UserID: "u-owner", TenantID: "t1", Role: "owner", OAuth: true}
	narrowAPIKey := httpx.Principal{UserID: "api-key", TenantID: "t1", Role: "api_key", APIKey: true, APIKeyScopes: `["api"]`}
	platformAdmin := httpx.Principal{UserID: "u-admin", TenantID: "t1", Role: "owner", IsPlatformAdmin: true}

	// Member, OAuth, and non-wildcard API keys rejected on API key endpoints.
	for _, p := range []httpx.Principal{member, oauthOwner, narrowAPIKey} {
		if rr := callWithPrincipal(t, h.listKeys, http.MethodGet, "/api/api-keys", nil, p, nil); rr.Code != http.StatusForbidden {
			t.Fatalf("listKeys allowed for %+v: %d", p, rr.Code)
		}
		if rr := callWithPrincipal(t, h.createKey, http.MethodPost, "/api/api-keys", map[string]any{"name": "k"}, p, nil); rr.Code != http.StatusForbidden {
			t.Fatalf("createKey allowed for %+v: %d", p, rr.Code)
		}
		if rr := callWithPrincipal(t, h.deleteKey, http.MethodDelete, "/api/api-keys/k1", nil, p, map[string]string{"id": "k1"}); rr.Code != http.StatusForbidden {
			t.Fatalf("deleteKey allowed for %+v: %d", p, rr.Code)
		}
	}
	// Owner can create key.
	created := callWithPrincipal(t, h.createKey, http.MethodPost, "/api/api-keys", map[string]any{"name": "owner-key"}, owner, nil)
	if created.Code != http.StatusCreated {
		t.Fatalf("owner createKey failed: %d %s", created.Code, created.Body.String())
	}

	// Onboarding bootstrap rejects member, OAuth, and API key.
	for _, p := range []httpx.Principal{member, oauthOwner, narrowAPIKey} {
		if rr := callWithPrincipal(t, h.bootstrap, http.MethodPost, "/api/tenant/onboarding/bootstrap", nil, p, nil); rr.Code != http.StatusForbidden {
			t.Fatalf("bootstrap allowed for %+v: %d", p, rr.Code)
		}
	}

	// Avatar & verify-email reject OAuth tokens.
	if rr := callWithPrincipal(t, h.putAvatar, http.MethodPost, "/api/me/avatar", nil, oauthOwner, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("OAuth allowed on putAvatar: %d", rr.Code)
	}
	if rr := callWithPrincipal(t, h.deleteAvatar, http.MethodDelete, "/api/me/avatar", nil, oauthOwner, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("OAuth allowed on deleteAvatar: %d", rr.Code)
	}
	if rr := callWithPrincipal(t, h.requestVerifyEmail, http.MethodPost, "/api/me/verify-email", nil, oauthOwner, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("OAuth allowed on requestVerifyEmail: %d", rr.Code)
	}

	// Case-insensitive secret filtering in listSettings.
	_, _ = d.DB.Exec(`INSERT INTO settings(id,owner_key,key,value) VALUES('s1','t1','mySecretKey','"top-secret"'),('s2','t1','email.transactional','"hidden"'),('s3','t1','ui.theme','"dark"')`)
	listed := callWithPrincipal(t, h.listSettings, http.MethodGet, "/api/settings", nil, owner, nil)
	if listed.Code != http.StatusOK || strings.Contains(listed.Body.String(), "top-secret") || strings.Contains(listed.Body.String(), "hidden") || !strings.Contains(listed.Body.String(), "ui.theme") {
		t.Fatalf("listSettings leaked secret or dropped safe setting: %d %s", listed.Code, listed.Body.String())
	}

	// /api/metrics requires platform admin interactive session.
	if rr := callWithPrincipal(t, h.apiMetrics, http.MethodGet, "/api/metrics", nil, owner, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("non-platform-admin accessed /api/metrics: %d", rr.Code)
	}
	if rr := callWithPrincipal(t, h.apiMetrics, http.MethodGet, "/api/metrics", nil, httpx.Principal{UserID: "u-admin", TenantID: "t1", IsPlatformAdmin: true, OAuth: true}, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("OAuth token accessed /api/metrics: %d", rr.Code)
	}
	if rr := callWithPrincipal(t, h.apiMetrics, http.MethodGet, "/api/metrics", nil, platformAdmin, nil); rr.Code != http.StatusOK {
		t.Fatalf("platform admin denied /api/metrics: %d", rr.Code)
	}
	_ = sha256.Size
	_ = hex.EncodeToString
}
