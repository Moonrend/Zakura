// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
)

func TestEffectiveWebGlobalConfigAndSpaceSwitch(t *testing.T) {
	h, agentID := newWebHandler(t)
	ctx := context.Background()
	agent, _ := h.store.GetAgent(ctx, "tenant", agentID)
	if err := h.putSetting(ctx, "tenant:tenant", "web-search", map[string]any{
		"defaultEngine": "tavily",
		"engines": map[string]any{
			"tavily": map[string]any{"enabled": true, "slots": []any{map[string]any{"usePlatform": false, "apiKey": "slot-tavily-key"}}},
			"serper": map[string]any{"apiKey": "flat-serper-key"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.putSetting(ctx, "tenant:tenant", "web-fetch", map[string]any{
		"defaultBackend": "firecrawl",
		"backends": map[string]any{
			"firecrawl": map[string]any{"enabled": true, "slots": []any{map[string]any{"usePlatform": false, "apiKey": "slot-fc-key"}}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	// Space and Agent defaultEngine/defaultBackend overrides are ignored; Space only has an on/off toggle.
	if err := h.mergeSpaceWebProviders(ctx, "tenant", agent.SpaceID, map[string]any{"webSearch": map[string]any{"defaultEngine": "serper"}, "webFetch": map[string]any{"defaultBackend": "native", "allowPrivateHosts": true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.updateAgentConfig(ctx, "tenant", agentID, nil, func(cfg map[string]any) error {
		cfg["providers"] = map[string]any{"webSearch": map[string]any{"enabled": false, "defaultEngine": "serper"}, "webFetch": map[string]any{"enabled": false, "allowPrivateHosts": true}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	effective, err := h.effectiveWeb(ctx, "tenant", agent.SpaceID, agentID)
	if err != nil {
		t.Fatal(err)
	}
	if effective.search.ID != "tavily" || effective.search.APIKey != "slot-tavily-key" || effective.searchSource != "tenant" || !effective.searchEnabled {
		t.Fatalf("unexpected search config: %#v", effective)
	}
	if effective.fetch.ID != "firecrawl" || effective.fetch.APIKey != "slot-fc-key" || effective.fetch.BaseURL != "https://api.firecrawl.dev" || !effective.fetchEnabled || effective.fetch.AllowPrivateHosts {
		t.Fatalf("unexpected fetch config: %#v", effective)
	}

	// Turning off Space web switch disables both web_search and web_fetch.
	if err := h.mergeSpaceWebProviders(ctx, "tenant", agent.SpaceID, map[string]any{"web": map[string]any{"enabled": false}}); err != nil {
		t.Fatal(err)
	}
	effective, err = h.effectiveWeb(ctx, "tenant", agent.SpaceID, agentID)
	if err != nil || effective.searchEnabled || effective.fetchEnabled {
		t.Fatalf("Space switch off should disable search and fetch: %v %#v", err, effective)
	}
	options, err := h.webProviderOptions(ctx, "tenant", agent.SpaceID, "")
	if err != nil {
		t.Fatal(err)
	}
	webOpt := options["web"].(map[string]any)
	if webOpt["enabled"] != false || webOpt["searchReady"] != false || webOpt["fetchReady"] != false || webOpt["searchConfigured"] != true || webOpt["fetchConfigured"] != true || webOpt["defaultEngine"] != "tavily" || webOpt["defaultBackend"] != "firecrawl" {
		t.Fatalf("unexpected web options when disabled: %#v", webOpt)
	}

	// Turning Space web switch back on restores both tools.
	if err := h.mergeSpaceWebProviders(ctx, "tenant", agent.SpaceID, map[string]any{"web": map[string]any{"enabled": true}}); err != nil {
		t.Fatal(err)
	}
	options, err = h.webProviderOptions(ctx, "tenant", agent.SpaceID, "")
	if err != nil {
		t.Fatal(err)
	}
	webOpt = options["web"].(map[string]any)
	if webOpt["enabled"] != true || webOpt["searchReady"] != true || webOpt["fetchReady"] != true {
		t.Fatalf("unexpected web options when enabled: %#v", webOpt)
	}
}

func TestEffectiveWebZeroAgentTruthfulConfigured(t *testing.T) {
	h, agentID := newWebHandler(t)
	ctx := context.Background()
	agent, _ := h.store.GetAgent(ctx, "tenant", agentID)
	if _, err := h.deps.DB.Exec(`DELETE FROM agents WHERE id=?`, agentID); err != nil {
		t.Fatal(err)
	}
	options, err := h.webProviderOptions(ctx, "tenant", agent.SpaceID, "")
	if err != nil {
		t.Fatal(err)
	}
	search := options["webSearch"].(map[string]any)
	fetch := options["webFetch"].(map[string]any)
	webOpt := options["web"].(map[string]any)
	if search["status"] != "unconfigured" || search["configured"] != false || len(search["engines"].([]map[string]any)) != 0 || webOpt["searchReady"] != false {
		t.Fatal(search)
	}
	if fetch["status"] != "ready" || fetch["effective"].(map[string]any)["defaultBackend"] != "native" || webOpt["fetchReady"] != true {
		t.Fatal(fetch)
	}
	if err = h.putSetting(ctx, "tenant:tenant", "web-fetch", map[string]any{"defaultBackend": "missing"}); err != nil {
		t.Fatal(err)
	}
	options, err = h.webProviderOptions(ctx, "tenant", agent.SpaceID, "")
	if err != nil || options["webFetch"].(map[string]any)["status"] != "unconfigured" {
		t.Fatalf("invented configured backend %v %#v", err, options)
	}
}

func TestWebConcurrentPartialSaveKeepsSiblings(t *testing.T) {
	h, agentID := newWebHandler(t)
	ctx := context.Background()
	agent, _ := h.store.GetAgent(ctx, "tenant", agentID)
	_, err := h.store.mutateSpaceConfig(ctx, "tenant", agent.SpaceID, func(cfg map[string]any) error {
		cfg["unrelated"] = "keep"
		cfg["providers"] = map[string]any{"mcp": map[string]any{"mode": "selected"}, "webSearch": map[string]any{"enabled": true, "defaultEngine": "tavily"}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for _, patch := range []map[string]any{{"web": map[string]any{"enabled": false}}, {"mcp": map[string]any{"exposeWorkspaceFs": false}}} {
		wg.Add(1)
		go func(patch map[string]any) {
			defer wg.Done()
			<-start
			if mcpPatch, ok := patch["mcp"]; ok {
				errs <- h.mergeSpaceMCPProviders(ctx, "tenant", agent.SpaceID, mcpPatch)
			} else {
				errs <- h.mergeSpaceWebProviders(ctx, "tenant", agent.SpaceID, patch)
			}
		}(patch)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	space, _ := h.store.GetSpace(ctx, "tenant", agent.SpaceID)
	var cfg map[string]any
	_ = json.Unmarshal(space.Config, &cfg)
	providers := nestedMap(cfg, "providers")
	webCfg := nestedMap(providers, "web")
	if cfg["unrelated"] != "keep" || nestedMap(providers, "mcp")["mode"] != "selected" || nestedMap(providers, "mcp")["exposeWorkspaceFs"] != false || webCfg["enabled"] != false {
		t.Fatal(cfg)
	}
	if _, hasLegacy := providers["webSearch"]; hasLegacy {
		t.Fatalf("legacy webSearch not cleared: %#v", providers)
	}
}

func TestWebPolicyPlatformCannotBeBroadened(t *testing.T) {
	h, agentID := newWebHandler(t)
	ctx := context.Background()
	agent, _ := h.store.GetAgent(ctx, "tenant", agentID)
	if err := h.putSetting(ctx, "platform", platformAgentWebDefaultsKey, map[string]any{"webSearchEnabled": false, "webFetchEnabled": false}); err != nil {
		t.Fatal(err)
	}
	if err := h.mergeSpaceWebProviders(ctx, "tenant", agent.SpaceID, map[string]any{"web": map[string]any{"enabled": true}}); err != nil {
		t.Fatal(err)
	}
	cfg, err := h.effectiveWeb(ctx, "tenant", agent.SpaceID, agentID)
	if err != nil || cfg.searchEnabled || cfg.fetchEnabled {
		t.Fatalf("platform policy broadened %v %#v", err, cfg)
	}
}
