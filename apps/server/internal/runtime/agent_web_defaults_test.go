// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"testing"
)

func setPlatformAgentWebDefaults(t *testing.T, h *handler, value string) {
	t.Helper()
	if _, err := h.deps.DB.Exec(`INSERT INTO settings(id,owner_key,key,value) VALUES('platform-web-defaults','platform','agents.web-defaults',?)`, value); err != nil {
		t.Fatal(err)
	}
}

func insertPlatformServiceEndpoint(t *testing.T, h *handler, key, endpoint string) {
	t.Helper()
	if _, err := h.deps.DB.Exec(`INSERT INTO platform_services(id,service_key,mode,endpoint_url,created_at,updated_at) VALUES(?,?,?,?,?,?)`, "ps-"+key, key, "external", endpoint, "now", "now"); err != nil {
		t.Fatal(err)
	}
}

func TestPlatformWebDefaultsDisableWebTools(t *testing.T) {
	h, agentID := newWebHandler(t)
	setPlatformAgentWebDefaults(t, h, `{"webSearchEnabled":false,"webFetchEnabled":false}`)
	if _, err := h.webSearchConfig(context.Background(), "tenant", agentID); err == nil || err.Error() != "web search is disabled for this agent" {
		t.Fatalf("expected disabled search, got %v", err)
	}
	if _, err := h.webFetchConfig(context.Background(), "tenant", agentID); err == nil || err.Error() != "web fetch is disabled for this agent" {
		t.Fatalf("expected disabled fetch, got %v", err)
	}
	names := catalogToolNames(t, h, agentID)
	if names["web_search"] || names["web_fetch"] {
		t.Fatalf("platform-disabled web tools should be hidden: %#v", names)
	}
}

func TestSpaceExplicitEnabledCannotBroadenPlatformDisabled(t *testing.T) {
	h, agentID := newWebHandler(t)
	record, _ := h.store.GetAgent(context.Background(), "tenant", agentID)
	if err := h.mergeSpaceWebProviders(context.Background(), "tenant", record.SpaceID, map[string]any{"web": map[string]any{"enabled": true}}); err != nil {
		t.Fatal(err)
	}
	setPlatformAgentWebDefaults(t, h, `{"webSearchEnabled":false}`)
	if _, err := h.webSearchConfig(context.Background(), "tenant", agentID); err == nil || err.Error() != "web search is disabled for this agent" {
		t.Fatalf("Space toggle must not broaden platform policy: %v", err)
	}
}

func TestPlatformDefaultEngineFallback(t *testing.T) {
	h, agentID := newWebHandler(t)
	if err := h.putSetting(context.Background(), "tenant:tenant", "web-search", map[string]any{
		"defaultEngine": "tavily",
		"engines": map[string]any{
			"tavily":  map[string]any{"apiKey": "t"},
			"searxng": map[string]any{},
		},
	}); err != nil {
		t.Fatal(err)
	}
	insertPlatformServiceEndpoint(t, h, "searxng", "http://searx.test")
	setPlatformAgentWebDefaults(t, h, `{"searchEngine":"searxng"}`)
	engine, err := h.webSearchConfig(context.Background(), "tenant", agentID)
	if err != nil {
		t.Fatal(err)
	}
	if engine.ID != "searxng" || engine.BaseURL != "http://searx.test" {
		t.Fatalf("platform default engine not applied: %+v", engine)
	}
}

func TestPlatformDefaultFetchBackendFallback(t *testing.T) {
	h, agentID := newWebHandler(t)
	if err := h.putSetting(context.Background(), "tenant:tenant", "web-fetch", map[string]any{"defaultBackend": "native"}); err != nil {
		t.Fatal(err)
	}
	insertPlatformServiceEndpoint(t, h, "jina-reader", "http://jina.test")
	setPlatformAgentWebDefaults(t, h, `{"fetchBackend":"jina-reader"}`)
	backend, err := h.webFetchConfig(context.Background(), "tenant", agentID)
	if err != nil {
		t.Fatal(err)
	}
	if backend.ID != "jina-reader" || backend.BaseURL != "http://jina.test" {
		t.Fatalf("platform default backend not applied: %+v", backend)
	}
}

func TestBuildAgentProvidersInheritsPlatformDefaults(t *testing.T) {
	h, agentID := newWebHandler(t)
	setPlatformAgentWebDefaults(t, h, `{"webSearchEnabled":false,"searchEngine":"searxng","fetchBackend":"jina-reader"}`)
	record, _ := h.store.GetAgent(context.Background(), "tenant", agentID)
	options, err := h.webProviderOptions(context.Background(), "tenant", record.SpaceID, agentID)
	if err != nil {
		t.Fatal(err)
	}
	search := options["webSearch"].(map[string]any)["agent"].(map[string]any)
	if search["enabled"] != false || options["webSearch"].(map[string]any)["effective"].(map[string]any)["defaultEngine"] != "searxng" {
		t.Fatalf("web search did not inherit platform defaults: %#v", search)
	}
	fetch := options["webFetch"].(map[string]any)["agent"].(map[string]any)
	if fetch["enabled"] != true || options["webFetch"].(map[string]any)["effective"].(map[string]any)["defaultBackend"] != "jina-reader" {
		t.Fatalf("web fetch did not inherit platform defaults: %#v", fetch)
	}
}

func TestBuildAgentProvidersIgnoresLegacyAgentOverrides(t *testing.T) {
	h, agentID := newWebHandlerWithConfig(t, `{"providers":{"webSearch":{"enabled":true,"defaultEngine":"tavily"}}}`)
	setPlatformAgentWebDefaults(t, h, `{"webSearchEnabled":false,"searchEngine":"searxng"}`)
	record, _ := h.store.GetAgent(context.Background(), "tenant", agentID)
	options, err := h.webProviderOptions(context.Background(), "tenant", record.SpaceID, agentID)
	if err != nil {
		t.Fatal(err)
	}
	search := options["webSearch"].(map[string]any)["agent"].(map[string]any)
	effective := options["webSearch"].(map[string]any)["effective"].(map[string]any)
	if search["enabled"] != false || search["defaultEngine"] != nil || effective["defaultEngine"] != "searxng" {
		t.Fatalf("legacy agent selection must not override global policy or engine: %#v effective=%#v", search, effective)
	}
}
