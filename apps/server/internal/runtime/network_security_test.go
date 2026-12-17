// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
)

func seedRuntimeUserSession(t *testing.T, d *appdeps.Dependencies, tenant, suffix, role string, platformAdmin bool) string {
	t.Helper()
	now := d.Clock().UTC()
	expires := now.Add(time.Hour)
	userID := "user-" + tenant + "-" + suffix
	sessionID := "sess-" + tenant + "-" + suffix
	email := userID + "@example.test"
	if _, err := d.DB.Exec(d.Rebind(`INSERT INTO users(id,email,password_hash,name,status,is_platform_admin,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)`), userID, email, "unused", suffix, "active", platformAdmin, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.DB.Exec(d.Rebind(`INSERT INTO tenant_memberships(id,tenant_id,user_id,role,status,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`), "m-"+userID, tenant, userID, role, "active", now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"sub": userID, "tenantId": tenant, "email": email, "role": role, "sid": sessionID, "isPlatformAdmin": platformAdmin, "iat": now.Unix(), "exp": expires.Unix()}).SignedString(d.Secret)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(tok))
	if _, err = d.DB.Exec(d.Rebind(`INSERT INTO user_sessions(id,user_id,tenant_id,email,role,is_platform_admin,token_hash,expires_at,last_seen_at,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`), sessionID, userID, tenant, email, role, platformAdmin, hex.EncodeToString(sum[:]), expires.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestNetworkAdminRBACAndProviderRegistry(t *testing.T) {
	d := testDeps(t)
	apiKey := seedTenant(t, d, "tenant")
	ownerToken := seedRuntimeUserSession(t, d, "tenant", "owner", "owner", false)
	memberToken := seedRuntimeUserSession(t, d, "tenant", "member", "member", false)

	router := chi.NewRouter()
	RegisterRoutes(router, d)
	srv := httptest.NewServer(router)
	defer srv.Close()
	client := srv.Client()

	adminRoutes := []struct {
		method, path string
		body         any
	}{
		{"PUT", "/api/settings/network/security", map[string]any{"enabled": true, "exposureEnabled": true}},
		{"GET", "/api/settings/network/audit", nil},
		{"PATCH", "/api/settings/network/exposure/providers/frp", map[string]any{"enabled": true}},
		{"POST", "/api/settings/network/exposure/providers/frp/test", nil},
		{"POST", "/api/settings/network/exposure/providers/cloudflare-named/create-tunnel", map[string]any{"name": "t"}},
		{"POST", "/api/settings/network/active-exposures/stop-all", nil},
		{"POST", "/api/settings/network/mesh/disconnect", map[string]any{}},
		{"POST", "/api/settings/network/mesh/acl/ensure-tags", map[string]any{}},
		{"PATCH", "/api/settings/network/mesh/oauth/tags", map[string]any{}},
	}
	for _, tc := range adminRoutes {
		for _, bad := range []struct {
			name, tok string
		}{{"member", memberToken}, {"apiKey", apiKey}} {
			code, out := doJSON(t, client, tc.method, srv.URL+tc.path, bad.tok, tc.body)
			if code != http.StatusForbidden {
				t.Fatalf("%s %s as %s: got %d %#v, want 403", tc.method, tc.path, bad.name, code, out)
			}
		}
	}

	// Unknown exposure provider must be rejected even for owner.
	code, out := doJSON(t, client, "PATCH", srv.URL+"/api/settings/network/exposure/providers/evil-custom", ownerToken, map[string]any{"enabled": true})
	if code != http.StatusBadRequest {
		t.Fatalf("unknown provider patch: got %d %#v, want 400", code, out)
	}
	code, out = doJSON(t, client, "POST", srv.URL+"/api/settings/network/exposure/providers/evil-custom/test", ownerToken, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("unknown provider test: got %d %#v, want 400", code, out)
	}

	// Owner succeeds on valid provider and security policy.
	code, out = doJSON(t, client, "PUT", srv.URL+"/api/settings/network/security", ownerToken, map[string]any{"enabled": true, "exposureEnabled": true, "defaultTtlMinutes": 30, "maxTtlMinutes": 60, "maxActivePerAgent": 2, "maxActivePerTenant": 5, "allowPublicExposure": true})
	if code != http.StatusOK {
		t.Fatalf("owner putNetworkSecurity: %d %#v", code, out)
	}
	code, out = doJSON(t, client, "GET", srv.URL+"/api/settings/network/audit", ownerToken, nil)
	if code != http.StatusOK {
		t.Fatalf("owner networkAudit: %d %#v", code, out)
	}

	// Resource-bound OAuth owner must also be rejected.
	store := NewStore(d)
	h := &handler{deps: d, store: store, service: NewService(store)}
	req := httptest.NewRequest(http.MethodGet, "/api/settings/network/audit", nil)
	req = req.WithContext(httpx.WithPrincipal(req.Context(), httpx.Principal{TenantID: "tenant", UserID: "u1", Role: "owner", OAuth: true, SpaceID: "sp-1"}))
	rec := httptest.NewRecorder()
	h.networkAudit(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("resource-bound OAuth owner reached networkAudit: %d", rec.Code)
	}
}

func TestNetworkExposureSSRFAndErrorSanitizationAndPolicyEnforcement(t *testing.T) {
	// 1. SSRF rejection when AllowPrivateProviders is false.
	t.Run("ssrf blocked when private providers disallowed", func(t *testing.T) {
		d := testDeps(t)
		d.ProviderTestPrivate = false
		seedTenant(t, d, "tenant")
		ownerToken := seedRuntimeUserSession(t, d, "tenant", "owner", "owner", false)
		router := chi.NewRouter()
		RegisterRoutes(router, d)
		srv := httptest.NewServer(router)
		defer srv.Close()

		for _, badURL := range []string{"http://127.0.0.1:8080/control", "http://169.254.169.254/latest/meta-data/"} {
			code, out := doJSON(t, srv.Client(), "PATCH", srv.URL+"/api/settings/network/exposure/providers/frp", ownerToken, map[string]any{
				"enabled": true,
				"config":  map[string]any{"controlUrl": badURL},
			})
			if code != http.StatusBadRequest {
				t.Fatalf("private controlUrl %q accepted: %d %#v", badURL, code, out)
			}
		}
	})

	// 2. Policy enforcement & bounded sanitized 502 error on createExposure.
	t.Run("policy enforcement and sanitized 502", func(t *testing.T) {
		var failUpstream bool
		controlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if failUpstream {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = io.WriteString(w, "INTERNAL_UPSTREAM_SECRET_BODY_DO_NOT_REFLECT")
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"url": "https://tunnel.example.test/1", "relayHost": "relay.example.test", "relayPort": 443})
		}))
		defer controlSrv.Close()

		d := testDeps(t)
		apiKey := seedTenant(t, d, "tenant")
		ownerToken := seedRuntimeUserSession(t, d, "tenant", "owner", "owner", false)
		store := NewStore(d)
		space, err := store.CreateSpace(context.Background(), "tenant", Space{Name: "S"})
		if err != nil {
			t.Fatal(err)
		}
		agent1, err := store.CreateAgent(context.Background(), "tenant", Agent{Name: "A1", SpaceID: space.ID})
		if err != nil {
			t.Fatal(err)
		}
		agent2, err := store.CreateAgent(context.Background(), "tenant", Agent{Name: "A2", SpaceID: space.ID})
		if err != nil {
			t.Fatal(err)
		}

		router := chi.NewRouter()
		RegisterRoutes(router, d)
		srv := httptest.NewServer(router)
		defer srv.Close()
		client := srv.Client()

		code, out := doJSON(t, client, "PATCH", srv.URL+"/api/settings/network/exposure/providers/frp", ownerToken, map[string]any{
			"enabled":   true,
			"isDefault": true,
			"config":    map[string]any{"controlUrl": controlSrv.URL},
		})
		if code != http.StatusOK {
			t.Fatalf("configure frp: %d %#v", code, out)
		}

		setPolicy := func(policy map[string]any) {
			t.Helper()
			c, o := doJSON(t, client, "PUT", srv.URL+"/api/settings/network/security", ownerToken, policy)
			if c != http.StatusOK {
				t.Fatalf("set policy: %d %#v", c, o)
			}
		}

		// enabled=false blocks exposure
		setPolicy(map[string]any{"enabled": false, "exposureEnabled": true, "allowPublicExposure": true, "agentsCanExpose": true})
		code, _ = doJSON(t, client, "POST", srv.URL+"/api/agents/"+agent1.ID+"/exposures", ownerToken, map[string]any{"port": 8080})
		if code != http.StatusForbidden {
			t.Fatalf("enabled=false allowed exposure: %d", code)
		}

		// allowTcpExposure=false blocks tcp
		setPolicy(map[string]any{"enabled": true, "exposureEnabled": true, "allowPublicExposure": true, "allowTcpExposure": false, "agentsCanExpose": true, "maxTtlMinutes": 60, "maxActivePerAgent": 1, "maxActivePerTenant": 2})
		code, _ = doJSON(t, client, "POST", srv.URL+"/api/agents/"+agent1.ID+"/exposures", ownerToken, map[string]any{"port": 8080, "protocol": "tcp"})
		if code != http.StatusForbidden {
			t.Fatalf("allowTcpExposure=false allowed tcp: %d", code)
		}

		// maxTtlMinutes blocks excessive TTL
		code, _ = doJSON(t, client, "POST", srv.URL+"/api/agents/"+agent1.ID+"/exposures", ownerToken, map[string]any{"port": 8080, "ttlMinutes": 120})
		if code != http.StatusForbidden {
			t.Fatalf("ttlMinutes > maxTtlMinutes allowed: %d", code)
		}

		// allowPublicExposure=false blocks public provider
		setPolicy(map[string]any{"enabled": true, "exposureEnabled": true, "allowPublicExposure": false, "agentsCanExpose": true, "maxTtlMinutes": 60, "maxActivePerAgent": 1, "maxActivePerTenant": 2})
		code, _ = doJSON(t, client, "POST", srv.URL+"/api/agents/"+agent1.ID+"/exposures", ownerToken, map[string]any{"port": 8080})
		if code != http.StatusForbidden {
			t.Fatalf("allowPublicExposure=false allowed public provider: %d", code)
		}

		// agentsCanExpose=false blocks API key caller
		setPolicy(map[string]any{"enabled": true, "exposureEnabled": true, "allowPublicExposure": true, "agentsCanExpose": false, "maxTtlMinutes": 60, "maxActivePerAgent": 1, "maxActivePerTenant": 2})
		code, _ = doJSON(t, client, "POST", srv.URL+"/api/agents/"+agent1.ID+"/exposures", apiKey, map[string]any{"port": 8080})
		if code != http.StatusForbidden {
			t.Fatalf("agentsCanExpose=false allowed API key: %d", code)
		}

		// requireUserApproval=true blocks API key caller
		setPolicy(map[string]any{"enabled": true, "exposureEnabled": true, "allowPublicExposure": true, "agentsCanExpose": true, "requireUserApproval": true, "maxTtlMinutes": 60, "maxActivePerAgent": 1, "maxActivePerTenant": 2})
		code, _ = doJSON(t, client, "POST", srv.URL+"/api/agents/"+agent1.ID+"/exposures", apiKey, map[string]any{"port": 8080})
		if code != http.StatusForbidden {
			t.Fatalf("requireUserApproval=true allowed API key: %d", code)
		}

		// 502 response must NOT reflect raw upstream body
		failUpstream = true
		setPolicy(map[string]any{"enabled": true, "exposureEnabled": true, "allowPublicExposure": true, "agentsCanExpose": true, "maxTtlMinutes": 60, "maxActivePerAgent": 1, "maxActivePerTenant": 1})
		code, out = doJSON(t, client, "POST", srv.URL+"/api/agents/"+agent1.ID+"/exposures", ownerToken, map[string]any{"port": 8080})
		if code != http.StatusBadGateway {
			t.Fatalf("expected 502 on upstream failure: %d %#v", code, out)
		}
		if strings.Contains(out["error"].(string), "INTERNAL_UPSTREAM_SECRET_BODY_DO_NOT_REFLECT") {
			t.Fatalf("502 reflected raw upstream body: %#v", out)
		}

		// maxActivePerAgent=1 and maxActivePerTenant=1
		failUpstream = false
		code, out = doJSON(t, client, "POST", srv.URL+"/api/agents/"+agent1.ID+"/exposures", ownerToken, map[string]any{"port": 8080, "ttlMinutes": 30})
		if code != http.StatusCreated {
			t.Fatalf("valid exposure failed: %d %#v", code, out)
		}
		code, _ = doJSON(t, client, "POST", srv.URL+"/api/agents/"+agent1.ID+"/exposures", ownerToken, map[string]any{"port": 8081, "ttlMinutes": 30})
		if code != http.StatusForbidden {
			t.Fatalf("maxActivePerAgent=1 exceeded: %d", code)
		}
		code, _ = doJSON(t, client, "POST", srv.URL+"/api/agents/"+agent2.ID+"/exposures", ownerToken, map[string]any{"port": 8082, "ttlMinutes": 30})
		if code != http.StatusForbidden {
			t.Fatalf("maxActivePerTenant=1 exceeded: %d", code)
		}
	})
}

func TestHeadscaleAdminHardening(t *testing.T) {
	t.Run("rejects empty user ID", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"user": map[string]any{"id": "", "name": "tenant-t1@"}})
		}))
		defer srv.Close()
		client := newHeadscaleAdminClient(srv.URL, "secret")
		if _, err := client.ensureTenantUser(context.Background(), "t1"); err == nil {
			t.Fatal("ensureTenantUser accepted empty user.ID")
		}
		if _, err := client.listTenantNodes(context.Background(), "t1"); err == nil {
			t.Fatal("listTenantNodes accepted empty user.ID")
		}
	})

	t.Run("client-side filters cross-tenant nodes", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case strings.HasPrefix(r.URL.Path, "/api/v1/user"):
				_ = json.NewEncoder(w).Encode(map[string]any{"users": []map[string]any{{"id": "42", "name": "tenant-t1@"}}})
			case strings.HasPrefix(r.URL.Path, "/api/v1/node"):
				_ = json.NewEncoder(w).Encode(map[string]any{"nodes": []map[string]any{
					{"id": "n1", "name": "mine", "user": map[string]any{"id": "42", "name": "tenant-t1@"}},
					{"id": "n2", "name": "other", "user": map[string]any{"id": "99", "name": "tenant-t2@"}},
					{"id": "n3", "name": "orphan", "user": map[string]any{"id": "", "name": ""}},
				}})
			}
		}))
		defer srv.Close()
		client := newHeadscaleAdminClient(srv.URL, "secret")
		nodes, err := client.listTenantNodes(context.Background(), "t1")
		if err != nil {
			t.Fatal(err)
		}
		if len(nodes) != 1 || nodes[0].ID != "n1" {
			t.Fatalf("cross-tenant nodes were not filtered: %#v", nodes)
		}
	})

	t.Run("disables redirects", func(t *testing.T) {
		redirected := false
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			redirected = true
			w.WriteHeader(http.StatusOK)
		}))
		defer target.Close()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL, http.StatusFound)
		}))
		defer srv.Close()
		client := newHeadscaleAdminClient(srv.URL, "secret")
		if _, err := client.listUsers(context.Background()); err == nil {
			t.Fatal("expected redirect response to fail")
		}
		if redirected {
			t.Fatal("headscaleAdminClient followed HTTP redirect")
		}
	})
}
