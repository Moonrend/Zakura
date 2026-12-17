package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
)

func TestStaleACPSavePreservesCurrentExecutionPolicy(t *testing.T) {
	for _, initial := range []string{`{}`, `{"executionMode":"host"}`} {
		t.Run(initial, func(t *testing.T) {
			h, agentID := newWebHandlerWithConfig(t, initial)
			original, config, err := h.agentConfig(context.Background(), "tenant", agentID)
			if err != nil {
				t.Fatal(err)
			}
			config["acp"] = map[string]any{"profiles": map[string]any{"example": map[string]any{"name": "Example"}}}
			if _, err := h.store.UpdateAgent(context.Background(), "tenant", agentID, map[string]any{"config": map[string]any{"executionMode": "sandbox", "cloud": map[string]any{"model": "newer"}}}); err != nil {
				t.Fatal(err)
			}
			if err := h.saveAgentConfig(context.Background(), "tenant", original, config); err != nil {
				t.Fatal(err)
			}
			_, saved, err := h.agentConfig(context.Background(), "tenant", agentID)
			if err != nil || saved["executionMode"] != "sandbox" || saved["cloud"].(map[string]any)["model"] != "newer" || saved["acp"] == nil {
				t.Fatalf("stale save changed unrelated settings: %#v err=%v", saved, err)
			}
		})
	}
}

func TestPublicAgentConfigReplacementCanChangeExecutionPolicy(t *testing.T) {
	h, agentID := newWebHandlerWithConfig(t, `{"executionMode":"sandbox","old":true}`)
	for _, config := range []map[string]any{{"executionMode": "host"}, {"executionMode": "sandbox"}, {}} {
		if _, err := h.store.UpdateAgent(context.Background(), "tenant", agentID, map[string]any{"config": config}); err != nil {
			t.Fatal(err)
		}
		a, err := h.store.GetAgent(context.Background(), "tenant", agentID)
		if err != nil {
			t.Fatal(err)
		}
		want, _ := json.Marshal(config)
		if string(a.Config) != string(want) {
			t.Fatalf("public replacement changed: got=%s want=%s", a.Config, want)
		}
	}
}

func TestConfigRoutesRetryWithoutLosingExecutionPolicy(t *testing.T) {
	h, agentID := newWebHandlerWithConfig(t, `{"executionMode":"host","cloud":{"model":"old","remove":"old"},"providers":{"custom":{"enabled":false}}}`)
	var raced atomic.Bool
	callback := "test:agent-policy-race"
	if err := h.deps.Gorm.Callback().Query().After("gorm:query").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table != "agents" || len(tx.Statement.Selects) != 1 || tx.Statement.Selects[0] != "config_json" || raced.Swap(true) {
			return
		}
		_, err := h.deps.DB.Exec(`UPDATE agents SET config_json=? WHERE id=?`, `{"executionMode":"sandbox","cloud":{"model":"newer","remove":"old"},"providers":{"custom":{"enabled":true}}}`, agentID)
		if err != nil {
			t.Errorf("concurrent save: %v", err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.deps.Gorm.Callback().Query().Remove(callback) })
	request := httptest.NewRequest(http.MethodPut, "/api/agents/"+agentID+"/cloud", strings.NewReader(`{"systemPrompt":"hello","remove":null}`))
	route := chi.NewRouteContext()
	route.URLParams.Add("id", agentID)
	ctx := context.WithValue(request.Context(), chi.RouteCtxKey, route)
	request = request.WithContext(httpx.WithPrincipal(ctx, httpx.Principal{TenantID: "tenant"}))
	response := httptest.NewRecorder()
	h.updateCloudConfig(response, request)
	if response.Code != http.StatusOK || !raced.Load() {
		t.Fatalf("route failed: %d %s raced=%v", response.Code, response.Body.String(), raced.Load())
	}
	_, config, err := h.agentConfig(context.Background(), "tenant", agentID)
	if err != nil || config["executionMode"] != "sandbox" {
		t.Fatalf("policy changed: %#v err=%v", config, err)
	}
	cloud := config["cloud"].(map[string]any)
	providers := config["providers"].(map[string]any)
	if cloud["model"] != "newer" || providers["custom"].(map[string]any)["enabled"] != true {
		t.Fatalf("unrelated settings changed: %#v", config)
	}
	if cloud["systemPrompt"] != "hello" || cloud["remove"] != nil {
		t.Fatalf("cloud patch not applied: %#v", cloud)
	}
}

func TestSpaceProvidersMemorySwitchAndLegacyRouteRemoval(t *testing.T) {
	d := testDeps(t)
	token := seedTenant(t, d, "tenant")
	store := NewStore(d)
	ctx := context.Background()
	space, err := store.CreateSpace(ctx, "tenant", Space{Name: "S", WorkspaceKind: "local"})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := store.CreateAgent(ctx, "tenant", Agent{Name: "A", SpaceID: space.ID, EnableMemory: true})
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	RegisterRoutes(router, d)
	server := httptest.NewServer(router)
	defer server.Close()
	client := server.Client()

	// Legacy Agent provider & binding routes must be gone.
	for _, path := range []string{"/api/agents/" + agent.ID + "/providers", "/api/agents/" + agent.ID + "/bindings"} {
		code, _ := doJSON(t, client, "GET", server.URL+path, token, nil)
		if code != http.StatusNotFound {
			t.Fatalf("expected legacy route %s to return 404, got %d", path, code)
		}
	}

	// Default Space memory state before any memory_providers row exists.
	code, opts := doJSON(t, client, "GET", server.URL+"/api/spaces/"+space.ID+"/providers", token, nil)
	if code != http.StatusOK {
		t.Fatalf("get space providers: %d %#v", code, opts)
	}
	memOpt, _ := opts["memory"].(map[string]any)
	if memOpt["enabled"] != true || memOpt["configured"] != false {
		t.Fatalf("unexpected initial memory option: %#v", memOpt)
	}
	if _, hasName := memOpt["defaultProviderName"]; hasName {
		t.Fatalf("unexpected defaultProviderName when unconfigured: %#v", memOpt)
	}

	// Seed a global default memory provider and verify configured + defaultProviderName.
	now := runtimeTimeString(d.Clock())
	if _, err := d.DB.Exec(`INSERT INTO memory_providers(id,tenant_id,name,slug,kind,config_json,secret_json,enabled,is_default,status,created_at,updated_at) VALUES('mp1','tenant','Default Memory','default','builtin','{}','{}',1,1,'ready',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	code, opts = doJSON(t, client, "GET", server.URL+"/api/spaces/"+space.ID+"/providers", token, nil)
	if code != http.StatusOK {
		t.Fatalf("get space providers after provider seed: %d %#v", code, opts)
	}
	memOpt, _ = opts["memory"].(map[string]any)
	if memOpt["enabled"] != true || memOpt["configured"] != true || memOpt["defaultProviderName"] != "Default Memory" {
		t.Fatalf("unexpected configured memory option: %#v", memOpt)
	}

	// Turn off Space memory switch alongside web switch and verify persistence + runtime enforcement.
	code, opts = doJSON(t, client, "PUT", server.URL+"/api/spaces/"+space.ID+"/providers", token, map[string]any{
		"web":    map[string]any{"enabled": false},
		"memory": map[string]any{"enabled": false},
	})
	if code != http.StatusOK {
		t.Fatalf("put space providers disable: %d %#v", code, opts)
	}
	if opts["memory"].(map[string]any)["enabled"] != false || opts["web"].(map[string]any)["enabled"] != false {
		t.Fatalf("switches not disabled: %#v", opts)
	}

	h := &handler{deps: d, store: store, service: NewService(store)}
	catalog, err := h.agentToolCatalog(ctx, "tenant", agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range catalog.Tools {
		if tool.Name == "memory_search" || tool.Name == "memory_remember" {
			t.Fatalf("memory tool %s still exposed when Space memory disabled", tool.Name)
		}
	}
	if err := h.authorizeAgentTool(ctx, "tenant", agent.ID, "", "memory_search", json.RawMessage(`{"query":"x"}`)); err == nil {
		t.Fatal("memory_search authorized while Space memory disabled")
	}
	if _, err := h.runBuiltinTool(ctx, "tenant", agent.ID, "memory_remember", json.RawMessage(`{"content":"x"}`)); err == nil {
		t.Fatal("memory_remember executed while Space memory disabled")
	}
	updatedSpace, _ := store.GetSpace(ctx, "tenant", space.ID)
	prompt := buildSystemPrompt(promptInput{Agent: agent, Space: updatedSpace, Tools: map[string]bool{}})
	if !strings.Contains(prompt, "- Memory: 未启用") {
		t.Fatalf("system prompt did not reflect disabled Space memory: %s", prompt)
	}

	// Re-enable Space memory switch and verify tools return.
	code, opts = doJSON(t, client, "PUT", server.URL+"/api/spaces/"+space.ID+"/providers", token, map[string]any{
		"memory": map[string]any{"enabled": true},
	})
	if code != http.StatusOK || opts["memory"].(map[string]any)["enabled"] != true || opts["web"].(map[string]any)["enabled"] != false {
		t.Fatalf("put space providers re-enable: %d %#v", code, opts)
	}
	catalog, err = h.agentToolCatalog(ctx, "tenant", agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	byName := catalogByName(catalog)
	if _, ok := byName["memory_search"]; !ok {
		t.Fatal("memory_search missing after re-enabling Space memory")
	}
	if _, ok := byName["memory_remember"]; !ok {
		t.Fatal("memory_remember missing after re-enabling Space memory")
	}
}
