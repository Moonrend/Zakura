// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

func TestACPConfigUsesSpaceCatalogAndPreservesMaskedSecrets(t *testing.T) {
	d := testDeps(t)
	token := seedTenant(t, d, "tenant")
	store := NewStore(d)
	space, _ := store.CreateSpace(context.Background(), "tenant", Space{Name: "S"})
	a, _ := store.CreateAgent(context.Background(), "tenant", Agent{Name: "A", SpaceID: space.ID})
	b, _ := store.CreateAgent(context.Background(), "tenant", Agent{Name: "B", SpaceID: space.ID})
	router := chi.NewRouter()
	RegisterRoutes(router, d)
	server := httptest.NewServer(router)
	defer server.Close()
	endpoint := server.URL + "/api/spaces/" + space.ID + "/acp/config"
	code, out := doJSON(t, server.Client(), http.MethodGet, endpoint, token, nil)
	if code != 200 || len(out["profiles"].([]any)) < 40 {
		t.Fatalf("catalog: %d %#v", code, out)
	}
	body := map[string]any{"agents": map[string]any{"custom": map[string]any{"enabled": true, "command": "custom-acp", "setupMode": "self", "env": map[string]any{"PRIVATE_TOKEN": "env-secret"}, "managed": map[string]any{"api_key": "sk-full-secret", "base_url": "https://example.test"}}}}
	code, out = doJSON(t, server.Client(), http.MethodPut, endpoint, token, body)
	if code != 200 {
		t.Fatalf("save: %d %#v", code, out)
	}
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), "full-secret") || strings.Contains(string(raw), "env-secret") {
		t.Fatalf("secret exposed: %s", raw)
	}
	code, out = doJSON(t, server.Client(), http.MethodGet, server.URL+"/api/agents/"+b.ID+"/acp/config", token, nil)
	if code != 200 {
		t.Fatalf("sibling read: %d %#v", code, out)
	}
	masked := out["config"].(map[string]any)
	code, out = doJSON(t, server.Client(), http.MethodPut, endpoint, token, masked)
	if code != 200 {
		t.Fatalf("masked save: %d %#v", code, out)
	}
	fresh, _ := store.GetSpace(context.Background(), "tenant", space.ID)
	var cfg map[string]any
	_ = json.Unmarshal(fresh.Config, &cfg)
	profile, err := acpRuntimeProfile(acpMap(cfg), "custom")
	if err != nil || stringMap(profile["env"])["PRIVATE_TOKEN"] != "env-secret" {
		t.Fatalf("masked env was persisted: %#v %v", profile, err)
	}
	parsed := parseACPConfig(acpMap(cfg))
	if parsed.Agents["custom"].Managed["api_key"] != "sk-full-secret" {
		t.Fatalf("masked key persisted: %#v", parsed)
	}
	for _, agent := range []Agent{a, b} {
		fresh, _ := store.GetAgent(context.Background(), "tenant", agent.ID)
		if string(fresh.Config) != "{}" {
			t.Fatalf("Agent was changed: %s", fresh.Config)
		}
	}
}

func TestACPConfigKeyScopeRestrictsAgentAliases(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	store := NewStore(d)
	s, _ := store.CreateSpace(context.Background(), "tenant", Space{Name: "S"})
	a, _ := store.CreateAgent(context.Background(), "tenant", Agent{Name: "A", SpaceID: s.ID})
	b, _ := store.CreateAgent(context.Background(), "tenant", Agent{Name: "B", SpaceID: s.ID})
	h := &handler{deps: d, store: store}
	for _, tc := range []struct {
		path      string
		principal httpx.Principal
		want      int
	}{
		{"/agents/" + a.ID + "/acp/config", httpx.Principal{TenantID: "tenant", APIKey: true, AgentID: a.ID}, 200},
		{"/agents/" + b.ID + "/acp/config", httpx.Principal{TenantID: "tenant", APIKey: true, AgentID: a.ID}, 404},
		{"/spaces/" + s.ID + "/acp/config", httpx.Principal{TenantID: "tenant", APIKey: true, AgentID: a.ID}, 404},
		{"/spaces/" + s.ID + "/acp/config", httpx.Principal{TenantID: "tenant", APIKey: true, SpaceID: s.ID}, 200},
		{"/spaces/" + s.ID + "/acp/config", httpx.Principal{TenantID: "tenant", APIKey: true, SpaceID: "other"}, 404},
	} {
		router := chi.NewRouter()
		router.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				next.ServeHTTP(w, r.WithContext(httpx.WithPrincipal(r.Context(), tc.principal)))
			})
		})
		router.Get("/agents/{id}/acp/config", h.getACPConfig)
		router.Get("/spaces/{spaceId}/acp/config", h.getACPConfig)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if w.Code != tc.want {
			t.Fatalf("%s got %d want %d: %s", tc.path, w.Code, tc.want, w.Body.String())
		}
	}
}

func TestACPConfigLegacyProfilesResolveUntilSpaceIsConfigured(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	store := NewStore(d)
	s, _ := store.CreateSpace(context.Background(), "tenant", Space{Name: "S"})
	a, _ := store.CreateAgent(context.Background(), "tenant", Agent{Name: "A", SpaceID: s.ID, Config: json.RawMessage(`{"acp":{"profiles":{"legacy":{"command":"legacy-acp","args":["--stdio"],"env":{"API_TOKEN":"secret"}}}}}`)})
	h := &handler{deps: d, store: store}
	profile, err := h.acpProfile(context.Background(), "tenant", a.ID, "legacy")
	if err != nil || profile["command"] != "legacy-acp" || len(stringSlice(profile["args"])) != 1 {
		t.Fatalf("legacy profile: %#v %v", profile, err)
	}
	if err = h.saveSpaceACP(context.Background(), "tenant", s.ID, map[string]any{"agents": map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	if _, err = h.acpProfile(context.Background(), "tenant", a.ID, "legacy"); err == nil {
		t.Fatal("deleted legacy profile came back from Agent config")
	}
}

func TestACPZakuraRouteAutoProvisionsAndHealsSpaceGatewayKey(t *testing.T) {
	d := testDeps(t)
	d.PublicURL = "https://localhost:8787"
	token := seedTenant(t, d, "tenant")
	store := NewStore(d)
	space, err := store.CreateSpace(context.Background(), "tenant", Space{Name: "S", WorkspaceKind: "host"})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := store.CreateAgent(context.Background(), "tenant", Agent{Name: "A", SpaceID: space.ID})
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	RegisterRoutes(router, d)
	server := httptest.NewServer(router)
	defer server.Close()

	// 1. UI-style save with modelProvider: "zakura" and no zakura_api_key / zakura_base_url.
	endpoint := server.URL + "/api/spaces/" + space.ID + "/acp/config"
	saveBody := map[string]any{
		"agents": map[string]any{
			"opencode": map[string]any{
				"enabled":       true,
				"setupMode":     "api_key",
				"modelProvider": "zakura",
				"managed":       map[string]any{"model": "gpt-5"},
			},
			"host-cli": map[string]any{
				"enabled":       true,
				"command":       "custom-acp",
				"setupMode":     "self",
				"modelProvider": "zakura",
				"managed":       map[string]any{},
			},
		},
	}
	code, out := doJSON(t, server.Client(), http.MethodPut, endpoint, token, saveBody)
	if code != http.StatusOK {
		t.Fatalf("put zakura acp config: %d %#v", code, out)
	}
	respCfg := out["config"].(map[string]any)["agents"].(map[string]any)["opencode"].(map[string]any)
	respManaged := respCfg["managed"].(map[string]any)
	if !isMaskedACPSecret(respManaged["zakura_api_key"].(string)) {
		t.Fatalf("expected masked zakura_api_key in response, got %#v", respManaged)
	}
	if respManaged["zakura_base_url"] != "https://host.docker.internal:8787/v1" {
		t.Fatalf("expected container gateway URL, got %#v", respManaged["zakura_base_url"])
	}

	// Host-executed custom command on host workspace keeps localhost.
	hostManaged := out["config"].(map[string]any)["agents"].(map[string]any)["host-cli"].(map[string]any)["managed"].(map[string]any)
	if hostManaged["zakura_base_url"] != "https://localhost:8787/v1" {
		t.Fatalf("expected host gateway URL, got %#v", hostManaged["zakura_base_url"])
	}

	// Verify persisted raw key works on /v1/models and cannot access /api/spaces.
	fresh, _ := store.GetSpace(context.Background(), "tenant", space.ID)
	var persisted map[string]any
	_ = json.Unmarshal(fresh.Config, &persisted)
	parsed := parseACPConfig(acpMap(persisted))
	mintedKey := parsed.Agents["opencode"].Managed["zakura_api_key"]
	if !strings.HasPrefix(mintedKey, acpManagedKeyPrefix) {
		t.Fatalf("expected %s key, got %q", acpManagedKeyPrefix, mintedKey)
	}
	if parsed.Agents["host-cli"].Managed["zakura_api_key"] != mintedKey {
		t.Fatalf("expected profiles in same Space to reuse Space gateway key")
	}
	code, modelsOut := doJSON(t, server.Client(), http.MethodGet, server.URL+"/v1/models", mintedKey, nil)
	if code != http.StatusOK {
		t.Fatalf("minted gateway key rejected by /v1/models: %d %#v", code, modelsOut)
	}
	code, _ = doJSON(t, server.Client(), http.MethodGet, server.URL+"/api/spaces", mintedKey, nil)
	if code != http.StatusForbidden {
		t.Fatalf("gateway-only key must not access control-plane API, got %d", code)
	}

	// Re-saving masked config preserves the minted key and base URL.
	maskedConfig := out["config"].(map[string]any)
	code, out = doJSON(t, server.Client(), http.MethodPut, endpoint, token, maskedConfig)
	if code != http.StatusOK {
		t.Fatalf("masked re-save: %d %#v", code, out)
	}
	fresh, _ = store.GetSpace(context.Background(), "tenant", space.ID)
	_ = json.Unmarshal(fresh.Config, &persisted)
	if parseACPConfig(acpMap(persisted)).Agents["opencode"].Managed["zakura_api_key"] != mintedKey {
		t.Fatalf("masked re-save overwrote minted key")
	}
	h := &handler{deps: d, store: store}
	if _, err := h.acpProfile(context.Background(), "tenant", agent.ID, "opencode"); err != nil {
		t.Fatalf("acpProfile after save: %v", err)
	}

	// 2. Existing Space saved without zakura_api_key / zakura_base_url self-heals on acpProfile,
	// while a scoped API key caller is not allowed to mint new API keys.
	otherSpace, _ := store.CreateSpace(context.Background(), "tenant", Space{Name: "LegacyZakura", WorkspaceKind: "local"})
	otherAgent, _ := store.CreateAgent(context.Background(), "tenant", Agent{Name: "B", SpaceID: otherSpace.ID})
	if err := h.saveSpaceACP(context.Background(), "tenant", otherSpace.ID, map[string]any{
		"agents": map[string]any{
			"codex": map[string]any{
				"enabled":       true,
				"setupMode":     "api_key",
				"modelProvider": "zakura",
				"managed":       map[string]any{"model": "gpt-5"},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	scopedCtx := httpx.WithPrincipal(context.Background(), httpx.Principal{TenantID: "tenant", APIKey: true, SpaceID: otherSpace.ID, APIKeyScopes: `["*"]`})
	if _, err := h.acpProfile(scopedCtx, "tenant", otherAgent.ID, "codex"); err == nil {
		t.Fatal("scoped API key must not mint a new Space gateway key")
	}
	userCtx := httpx.WithPrincipal(context.Background(), httpx.Principal{TenantID: "tenant", UserID: "user-1", Role: "owner"})
	runtimeProfile, err := h.acpProfile(userCtx, "tenant", otherAgent.ID, "codex")
	if err != nil {
		t.Fatalf("expected existing Space to self-heal on acpProfile, got: %v", err)
	}
	env := stringMap(runtimeProfile["env"])
	if !strings.HasPrefix(env["OPENAI_API_KEY"], acpManagedKeyPrefix) || env["OPENAI_BASE_URL"] != "https://host.docker.internal:8787/v1" {
		t.Fatalf("unexpected healed launch env: %#v", env)
	}
}

func TestACPEnablingWithoutModelProviderDefaultsToZakuraAndHealsEmptyNative(t *testing.T) {
	d := testDeps(t)
	d.PublicURL = "https://localhost:8787"
	token := seedTenant(t, d, "tenant")
	store := NewStore(d)
	space, err := store.CreateSpace(context.Background(), "tenant", Space{Name: "AutoKey", WorkspaceKind: "local"})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := store.CreateAgent(context.Background(), "tenant", Agent{Name: "A", SpaceID: space.ID})
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	RegisterRoutes(router, d)
	server := httptest.NewServer(router)
	defer server.Close()

	// 1. Enabling a Zakura-route-capable profile without modelProvider defaults to zakura and mints a Space key.
	endpoint := server.URL + "/api/spaces/" + space.ID + "/acp/config"
	code, out := doJSON(t, server.Client(), http.MethodPut, endpoint, token, map[string]any{
		"agents": map[string]any{
			"opencode": map[string]any{
				"enabled": true,
			},
			"claude-code": map[string]any{
				"enabled":       true,
				"modelProvider": "zakura",
			},
		},
	})
	if code != http.StatusOK {
		t.Fatalf("put config: %d %#v", code, out)
	}
	oc := out["config"].(map[string]any)["agents"].(map[string]any)["opencode"].(map[string]any)
	if oc["modelProvider"] != "zakura" {
		t.Fatalf("expected opencode to default to zakura route, got %#v", oc)
	}
	ocManaged := oc["managed"].(map[string]any)
	if !isMaskedACPSecret(ocManaged["zakura_api_key"].(string)) || ocManaged["zakura_base_url"] != "https://host.docker.internal:8787/v1" {
		t.Fatalf("expected auto-provisioned zakura key & base URL, got %#v", ocManaged)
	}
	ccManaged := out["config"].(map[string]any)["agents"].(map[string]any)["claude-code"].(map[string]any)["managed"].(map[string]any)
	if ccManaged["zakura_api_key"] != nil && ccManaged["zakura_api_key"] != "" {
		t.Fatalf("non-zakura-route builtin profile must not receive zakura_api_key: %#v", ccManaged)
	}

	h := &handler{deps: d, store: store}
	userCtx := httpx.WithPrincipal(context.Background(), httpx.Principal{TenantID: "tenant", UserID: "user-1", Role: "owner"})
	profile, err := h.acpProfile(userCtx, "tenant", agent.ID, "opencode")
	if err != nil {
		t.Fatalf("acpProfile(opencode): %v", err)
	}
	env := stringMap(profile["env"])
	if !strings.HasPrefix(env["OPENAI_API_KEY"], acpManagedKeyPrefix) || env["OPENCODE_API_KEY"] != env["OPENAI_API_KEY"] {
		t.Fatalf("expected auto-provisioned key in launch env, got %#v", env)
	}

	// 2. Existing Space saved earlier with native + empty api_key self-heals on acpProfile instead of failing
	// with "ACP profile requires API key", while scoped API keys still cannot mint new keys.
	legacySpace, _ := store.CreateSpace(context.Background(), "tenant", Space{Name: "EmptyNative", WorkspaceKind: "local"})
	legacyAgent, _ := store.CreateAgent(context.Background(), "tenant", Agent{Name: "B", SpaceID: legacySpace.ID})
	if err := h.saveSpaceACP(context.Background(), "tenant", legacySpace.ID, map[string]any{
		"agents": map[string]any{
			"opencode": map[string]any{
				"enabled":       true,
				"setupMode":     "api_key",
				"modelProvider": "native",
				"managed":       map[string]any{},
			},
			"claude-code": map[string]any{
				"enabled":       true,
				"setupMode":     "api_key",
				"modelProvider": "native",
				"managed":       map[string]any{},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	scopedCtx := httpx.WithPrincipal(context.Background(), httpx.Principal{TenantID: "tenant", APIKey: true, SpaceID: legacySpace.ID, APIKeyScopes: `["*"]`})
	if _, err := h.acpProfile(scopedCtx, "tenant", legacyAgent.ID, "opencode"); err == nil {
		t.Fatal("scoped API key must not mint a new Space gateway key during fallback")
	}
	freshBefore, _ := store.GetSpace(context.Background(), "tenant", legacySpace.ID)
	var beforeCfg map[string]any
	_ = json.Unmarshal(freshBefore.Config, &beforeCfg)
	if parseACPConfig(acpMap(beforeCfg)).Agents["opencode"].ModelProvider != "native" {
		t.Fatalf("failed scoped fallback must leave Space config untouched")
	}
	healed, err := h.acpProfile(userCtx, "tenant", legacyAgent.ID, "opencode")
	if err != nil {
		t.Fatalf("expected empty native opencode to self-heal with Zakura key, got: %v", err)
	}
	healedEnv := stringMap(healed["env"])
	if !strings.HasPrefix(healedEnv["OPENAI_API_KEY"], acpManagedKeyPrefix) || healedEnv["OPENAI_BASE_URL"] != "https://host.docker.internal:8787/v1" {
		t.Fatalf("unexpected healed launch env: %#v", healedEnv)
	}
	if _, err := h.acpProfile(userCtx, "tenant", legacyAgent.ID, "claude-code"); err == nil || !strings.Contains(err.Error(), "ACP profile requires") {
		t.Fatalf("expected non-zakura-route profile without API key to still fail, got: %v", err)
	}
}

func TestACPZakuraRouteHealsLegacyZakKeyAndStaleComposeBaseURL(t *testing.T) {
	d := testDeps(t)
	d.PublicURL = "https://zakura-api.moonrend.com"
	_ = seedTenant(t, d, "tenant")
	store := NewStore(d)
	space, err := store.CreateSpace(context.Background(), "tenant", Space{Name: "RemoteNodeSpace", WorkspaceKind: "container"})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := store.CreateAgent(context.Background(), "tenant", Agent{Name: "Coder", SpaceID: space.ID})
	if err != nil {
		t.Fatal(err)
	}
	h := &handler{deps: d, store: store}

	// Seed an active legacy `zak_` Space gateway key (pre-`zak_acp_` format) and a stale
	// internal Docker Compose base URL (`http://zakura:8787/v1`) as observed in production.
	legacyKey := "zak_legacy_route_secret_1234567890"
	sum := sha256.Sum256([]byte(legacyKey))
	if err := d.Gorm.Table("api_keys").Create(map[string]any{
		"id":         store.id(),
		"tenant_id":  "tenant",
		"space_id":   space.ID,
		"name":       "acp:codex:zakura-route",
		"key_prefix": legacyKey[:12],
		"key_hash":   hex.EncodeToString(sum[:]),
		"scopes":     `["gateway:models","gateway:chat"]`,
		"created_at": runtimeTimeString(store.now()),
	}).Error; err != nil {
		t.Fatal(err)
	}

	if err := h.saveSpaceACP(context.Background(), "tenant", space.ID, map[string]any{
		"agents": map[string]any{
			"codex": map[string]any{
				"enabled":       true,
				"setupMode":     "oauth",
				"modelProvider": "zakura",
				"managed": map[string]any{
					"zakura_api_key":  legacyKey,
					"zakura_base_url": "http://zakura:8787/v1",
				},
			},
			"opencode": map[string]any{
				"enabled":       true,
				"setupMode":     "api_key",
				"modelProvider": "zakura",
				"managed": map[string]any{
					"zakura_api_key":  "zak_revoked_or_missing_key",
					"zakura_base_url": "http://zakura:8787/v1",
				},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}

	userCtx := httpx.WithPrincipal(context.Background(), httpx.Principal{TenantID: "tenant", UserID: "user-1", Role: "owner"})

	// 1. Active legacy `zak_` key is preserved while stale `http://zakura:8787/v1` heals to PublicURL/v1.
	codexProfile, err := h.acpProfile(userCtx, "tenant", agent.ID, "codex")
	if err != nil {
		t.Fatalf("acpProfile(codex) failed: %v", err)
	}
	codexEnv := stringMap(codexProfile["env"])
	if codexEnv["OPENAI_API_KEY"] != legacyKey {
		t.Fatalf("expected active legacy zak_ key to be preserved, got %q", codexEnv["OPENAI_API_KEY"])
	}
	if codexEnv["OPENAI_BASE_URL"] != "https://zakura-api.moonrend.com/v1" || codexEnv["ZAKURA_BASE_URL"] != "https://zakura-api.moonrend.com/v1" {
		t.Fatalf("expected healed public gateway base URL, got OPENAI_BASE_URL=%q ZAKURA_BASE_URL=%q", codexEnv["OPENAI_BASE_URL"], codexEnv["ZAKURA_BASE_URL"])
	}

	// 2. Missing/revoked legacy `zak_` key mints a fresh `zak_acp_` key AND heals `zakura_base_url`.
	opencodeProfile, err := h.acpProfile(userCtx, "tenant", agent.ID, "opencode")
	if err != nil {
		t.Fatalf("acpProfile(opencode) failed: %v", err)
	}
	opencodeEnv := stringMap(opencodeProfile["env"])
	if !strings.HasPrefix(opencodeEnv["OPENAI_API_KEY"], acpManagedKeyPrefix) {
		t.Fatalf("expected missing legacy zak_ key to heal to %s*, got %q", acpManagedKeyPrefix, opencodeEnv["OPENAI_API_KEY"])
	}
	if opencodeEnv["OPENAI_BASE_URL"] != "https://zakura-api.moonrend.com/v1" {
		t.Fatalf("expected healed opencode OPENAI_BASE_URL, got %q", opencodeEnv["OPENAI_BASE_URL"])
	}
}
