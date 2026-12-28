// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/migrations"
	"github.com/go-chi/chi/v5"
)

func TestSpaceModelDefaultsMigration(t *testing.T) {
	checkSpaceModelMigration(t, testDeps(t))
}

func TestPostgresSpaceModelDefaultsMigration(t *testing.T) {
	checkSpaceModelMigration(t, runtimePostgresDeps(t))
}

func checkSpaceModelMigration(t *testing.T, d *appdeps.Dependencies) {
	ctx := context.Background()
	store := NewStore(d)
	for _, tenant := range []string{"tenant", "other"} {
		seedTenant(t, d, tenant)
		up, err := store.CreateUpstream(ctx, tenant, Upstream{Name: "provider", Protocol: "openai"})
		if err != nil {
			t.Fatal(err)
		}
		alias := "default-" + tenant
		for _, model := range []string{"summary", "disabled"} {
			if err := d.Gorm.Exec(`INSERT INTO upstream_models(id,tenant_id,upstream_id,native_model,canonical_model,capability,created_at,updated_at) VALUES(?,?,?,?,?,'chat','now','now')`, tenant+model, tenant, up.ID, model, model).Error; err != nil {
				t.Fatal(err)
			}
		}
		if _, err := store.CreateRoute(ctx, tenant, ModelRoute{Name: "disabled", UpstreamID: up.ID, Model: "disabled", Capability: "chat", Status: "disabled"}); err != nil {
			t.Fatal(err)
		}
		if err := d.Gorm.Exec(`INSERT INTO upstream_models(id,tenant_id,upstream_id,native_model,canonical_model,capability,meta_json,created_at,updated_at) VALUES(?,?,?,'clip','clip','chat','{"modalities":{"output":["video"]}}','now','now')`, tenant+"video", tenant, up.ID).Error; err != nil {
			t.Fatal(err)
		}
		_, err = store.CreateRoute(ctx, tenant, ModelRoute{Name: "default", UpstreamID: up.ID, Model: "native", Alias: &alias, Capability: "chat", IsDefault: true})
		if err != nil {
			t.Fatal(err)
		}
		for _, capability := range []string{"chat", "image"} {
			if err := d.Gorm.Exec(`INSERT INTO upstream_models(id,tenant_id,upstream_id,native_model,canonical_model,capability,is_default,created_at,updated_at) VALUES(?,?,?,?,?,?,TRUE,'now','now')`, tenant+capability, tenant, up.ID, "old-"+capability, "old-"+capability, capability).Error; err != nil {
				t.Fatal(err)
			}
		}
		for _, name := range []string{"empty", "custom"} {
			config := json.RawMessage(`{"untouched":9007199254740993}`)
			if name == "custom" {
				config = json.RawMessage(`{"cloud":{"model":"mine","compactModel":"fast","gatewayModelMap":{"a":"b"}},"untouched":9007199254740993}`)
			}
			if _, err = store.CreateSpace(ctx, tenant, Space{Name: name, Config: config}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := d.Gorm.Exec(`DELETE FROM schema_migrations WHERE name='space_model_defaults'`).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := migrations.Apply(ctx, d.DB, d.Dialect, d.Rebind); err != nil {
			t.Fatal(err)
		}
	}
	for _, tenant := range []string{"tenant", "other"} {
		spaces, err := store.ListSpaces(ctx, tenant)
		routes, routeErr := store.ListRoutes(ctx, tenant, "chat")
		if routeErr != nil || len(routes) == 0 {
			t.Fatalf("routes %v %v", routes, routeErr)
		}
		if len(routes) != 4 {
			t.Fatalf("expected one route per deployment, got %+v", routes)
		}
		for _, route := range routes {
			if route.Model == "disabled" && route.Status != "disabled" || route.Model == "summary" && route.Status != "ready" {
				t.Fatalf("incorrect migrated status %+v", route)
			}
		}
		if metadata, e := store.routesWithMetadata(ctx, tenant, routes); e != nil || len(metadata) != len(routes) {
			t.Fatalf("route metadata %v", e)
		}
		if err != nil || len(spaces) != 2 {
			t.Fatalf("spaces %v %v", spaces, err)
		}
		for _, space := range spaces {
			cloud := gwMap(catalogMetaJSON(string(space.Config))["cloud"])
			if cloud["imageModel"] != "old-image" || cloud["imageModelRouteId"] != "legacy-"+tenant+"image" || !strings.Contains(string(space.Config), "untouched") {
				t.Fatalf("inventory default %s", space.Config)
			}
			if space.Name == "custom" {
				if cloud["model"] != "mine" || cloud["modelRouteId"] != nil || cloud["compactModel"] != "fast" || gwMap(cloud["gatewayModelMap"])["a"] != "b" {
					t.Fatalf("overwrite %s", space.Config)
				}
			} else if cloud["model"] != "default-"+tenant || gwStr(cloud["modelRouteId"]) == "" {
				t.Fatalf("tenant isolation %s", space.Config)
			}
		}
		if countDefaultRoutes(t, d, tenant, "chat") != 0 {
			t.Fatal("legacy default still active")
		}
		if countModelRoutes(t, d, tenant, "video") != 1 {
			t.Fatal("unrouted legacy video missing")
		}
	}
}

func TestSpaceModelSelectionAndMediaGateway(t *testing.T) {
	ctx := context.Background()
	h, p := gatewayTestHandler(t)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"model": body["model"], "path": r.URL.Path})
	}))
	defer provider.Close()
	up, err := h.store.CreateUpstream(ctx, p.TenantID, Upstream{Name: "multimodal", Protocol: "openai", Config: raw(map[string]any{"baseUrl": provider.URL})})
	if err != nil {
		t.Fatal(err)
	}
	put := func(body map[string]any, code int) {
		t.Helper()
		req := httptest.NewRequest("PUT", "/", strings.NewReader(string(raw(body))))
		route := chi.NewRouteContext()
		route.URLParams.Add("id", p.SpaceID)
		req = req.WithContext(context.WithValue(httpx.WithPrincipal(ctx, httpx.Principal{TenantID: p.TenantID}), chi.RouteCtxKey, route))
		w := httptest.NewRecorder()
		h.spaceGatewayConfig(w, req)
		if w.Code != code {
			t.Fatalf("save %d %s", w.Code, w.Body.String())
		}
	}
	put(map[string]any{"model": "text", "toolModel": "small", "memoryModel": "specific"}, 200)
	put(map[string]any{"evaluationModel": "jev-latest"}, 403)
	for _, tc := range []struct{ cap, operation, path string }{{"video", "videos", "/v1/videos"}, {"image", "images", "/v1/images/generations"}, {"embedding", "embeddings", "/v1/embeddings"}, {"rerank", "rerank", "/v1/rerank"}} {
		for _, id := range []string{"other-" + tc.cap, tc.cap} {
			if err := h.syncRemoteModel(ctx, p.TenantID, up.ID, "now", remoteModel{ID: id, Capability: tc.cap}); err != nil {
				t.Fatal(err)
			}
		}
		routes, err := h.store.ListRoutes(ctx, p.TenantID, tc.cap)
		if err != nil || len(routes) != 2 {
			t.Fatalf("routes %v %v", routes, err)
		}
		put(map[string]any{"compactModelRouteId": routes[1].ID}, 400)
		put(map[string]any{tc.cap + "ModelRouteId": routes[1].ID}, 200)
		for _, scope := range []string{"chat", tc.cap} {
			key := p
			key.APIKeyScopes = `["gateway:` + scope + `"]`
			req := httptest.NewRequest("POST", tc.path, strings.NewReader(`{"prompt":"test"}`))
			w := httptest.NewRecorder()
			h.gateway(tc.cap, tc.operation)(w, req.WithContext(httpx.WithPrincipal(ctx, key)))
			if scope == "chat" && w.Code != 403 || scope == tc.cap && w.Code != 200 {
				t.Fatalf("%s via %s: %d %s", tc.cap, scope, w.Code, w.Body.String())
			}
		}
		for _, explicit := range []string{"", routes[0].Model} {
			req := httptest.NewRequest("POST", tc.path, strings.NewReader(string(raw(map[string]any{"model": explicit, "prompt": "test"}))))
			w := httptest.NewRecorder()
			h.gateway(tc.cap, tc.operation)(w, req.WithContext(httpx.WithPrincipal(ctx, p)))
			body, _ := io.ReadAll(w.Result().Body)
			result := catalogMetaJSON(string(body))
			if w.Code != 200 || result["model"] != firstNonEmpty(explicit, routes[1].Model) || result["path"] != tc.path {
				t.Fatalf("gateway %d %s", w.Code, body)
			}
		}
		put(map[string]any{tc.cap + "Model": nil}, 200)
	}
	space, _ := h.store.GetSpace(ctx, p.TenantID, p.SpaceID)
	defaults := parseCloudConfig(space.Config)
	if defaults.Model != "text" || defaults.TitleModel != "small" || defaults.MemoryModel != "specific" || strings.Contains(string(space.Config), "RouteId") {
		t.Fatalf("settings %s", space.Config)
	}
}

func TestSpaceModelCapabilityEditAndSyncPreserveOverrides(t *testing.T) {
	d := testDeps(t)
	token := seedProviderAdmin(t, d, "tenant")
	store := NewStore(d)
	ctx := context.Background()
	up, err := store.CreateUpstream(ctx, "tenant", Upstream{Name: "relay", Protocol: "openai"})
	if err != nil {
		t.Fatal(err)
	}
	h := &handler{deps: d, store: store}
	for i, limit := range []int{32000, 128000, 256000} {
		if i == 2 {
			if err = d.Gorm.Exec(`UPDATE upstream_models SET meta_json='{"contextLimit":96000,"discovered":{"contextLimit":128000}}' WHERE tenant_id='tenant'`).Error; err != nil {
				t.Fatal(err)
			}
		}
		err = h.syncRemoteModel(ctx, "tenant", up.ID, "now", remoteModel{ID: "multimedia", Capability: "chat", Meta: map[string]any{"contextLimit": limit}})
		if err != nil {
			t.Fatal(err)
		}
		p, err := NewService(store).contextPolicy(ctx, "tenant", "namespace/multimedia")
		if i == 2 {
			limit = 96000
		}
		if err != nil || p.Window != limit {
			t.Fatalf("sync %d: %+v %v", i, p, err)
		}
	}
	var id string
	if err := d.DB.QueryRow(`SELECT id FROM upstream_models WHERE native_model='multimedia'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	RegisterRoutes(router, d)
	server := httptest.NewServer(router)
	defer server.Close()
	code, body := doJSON(t, server.Client(), "PATCH", server.URL+"/api/upstream-models/"+id, token, map[string]any{"capability": "video"})
	if code != 200 || countModelRoutes(t, d, "tenant", "video") != 1 || countModelRoutes(t, d, "tenant", "chat") != 0 {
		t.Fatalf("capability edit %d %#v", code, body)
	}
}

func TestSpaceModelACPPinUsesSelectedProviderLimits(t *testing.T) {
	ctx := context.Background()
	h, p := gatewayTestHandler(t)
	alias := "same"
	var pinned ModelRoute
	for i, name := range []string{"first", "second"} {
		up, err := h.store.CreateUpstream(ctx, p.TenantID, Upstream{Name: name, Protocol: "openai"})
		if err != nil {
			t.Fatal(err)
		}
		pinned, err = h.store.CreateRoute(ctx, p.TenantID, ModelRoute{Name: name, UpstreamID: up.ID, Alias: &alias, Model: name, Priority: i + 1, Options: raw(map[string]any{"contextLimit": (i + 1) * 64000})})
		if err != nil {
			t.Fatal(err)
		}
	}
	models, preferred, err := h.acpGatewayModels(ctx, p.TenantID, cloudConfig{Model: alias, ModelRouteID: pinned.ID})
	if err != nil || preferred != pinned.ID || len(models) != 2 || models[1].ID != pinned.ID || models[1].ContextLimit != 128000 {
		t.Fatalf("pin %s %+v %v", preferred, models, err)
	}
}

func TestSpaceCompactModelManualAndOverrides(t *testing.T) {
	ctx := context.Background()
	s, a, sess := loopHarness(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["stream"] == true {
			_, _ = io.WriteString(w, textCompletion(strings.Repeat("result ", 3000)))
			return
		}
		if body["model"] != "small" {
			t.Errorf("summary used %v", body["model"])
		}
		_, _ = io.WriteString(w, textCompletion("summary"))
	})
	routes, _ := s.store.ListRoutes(ctx, "tenant", "chat")
	route, err := s.store.CreateRoute(ctx, "tenant", ModelRoute{Name: "small", UpstreamID: routes[0].UpstreamID, Capability: "chat", Model: "small"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.store.mutateSpaceConfig(ctx, "tenant", a.SpaceID, func(config map[string]any) error {
		config["cloud"] = map[string]any{"modelRouteId": routes[0].ID, "compactModelRouteId": route.ID}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	space, _ := s.store.GetSpace(ctx, "tenant", a.SpaceID)
	if m, err := s.turnModel(ctx, "tenant", a, space, sess); err != nil || m != routes[0].ID {
		t.Fatal(m, err)
	}
	a.Config = json.RawMessage(`{"cloud":{"model":"bot"}}`)
	if m, _ := s.turnModel(ctx, "tenant", a, space, sess); m != "bot" {
		t.Fatal(m)
	}
	selected := "session"
	if m, _ := s.turnModel(ctx, "tenant", a, space, Session{Model: &selected}); m != selected {
		t.Fatal(m)
	}
	run, _, err := s.StartTurn(ctx, "tenant", a.ID, sess.ID, "research", nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	waitForAgentRun(t, s.store, a.ID, sess.ID, run.ID)
	report, err := s.CompactSession(ctx, "tenant", a.ID, sess.ID)
	if err != nil || !report.Compacted || report.Model != route.ID {
		t.Fatalf("manual %+v %v", report, err)
	}
}
