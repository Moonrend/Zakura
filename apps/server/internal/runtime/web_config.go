// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

type effectiveWebConfig struct {
	search                            webSearchEngine
	fetch                             webFetchBackend
	spaceEnabled                      bool
	searchEnabled, fetchEnabled       bool
	searchConfigured, fetchConfigured bool
	searchErr, fetchErr               error
	searchSource, fetchSource         string
	searchChoices, fetchChoices       []map[string]any
	searchDefault, fetchDefault       string
}

func (h *handler) tenantWebSetting(ctx context.Context, tenant, key string) (map[string]any, error) {
	value, err := h.getSetting(ctx, "tenant:"+tenant, key)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return map[string]any{}, nil
	}
	return value, err
}

func configMap(raw json.RawMessage) map[string]any {
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return out
}

func narrowedEnabled(parent bool, override map[string]any) bool {
	if enabled, ok := override["enabled"].(bool); ok {
		return parent && enabled
	}
	return parent
}

func spaceWebEnabled(providers map[string]any) bool {
	if web, ok := providers["web"].(map[string]any); ok {
		if enabled, ok := web["enabled"].(bool); ok {
			return enabled
		}
	}
	for _, key := range []string{"webSearch", "webFetch"} {
		if legacy, ok := providers[key].(map[string]any); ok {
			if enabled, ok := legacy["enabled"].(bool); ok && !enabled {
				return false
			}
		}
	}
	return true
}

func (h *handler) spaceWebToolDefaults(ctx context.Context, tenant, spaceID string) (platformWebToolDefaults, error) {
	defaults := h.platformWebToolDefaults(ctx)
	if spaceID != "" {
		space, err := h.store.GetSpace(ctx, tenant, spaceID)
		if err != nil {
			return defaults, err
		}
		if !spaceWebEnabled(nestedMap(configMap(space.Config), "providers")) {
			defaults.webSearchEnabled = false
			defaults.webFetchEnabled = false
			return defaults, nil
		}
	}
	if tenant != "" {
		if searchSettings, err := h.tenantWebSetting(ctx, tenant, "web-search"); err == nil {
			defaults.webSearchEnabled = narrowedEnabled(defaults.webSearchEnabled, searchSettings)
		}
		if fetchSettings, err := h.tenantWebSetting(ctx, tenant, "web-fetch"); err == nil {
			defaults.webFetchEnabled = narrowedEnabled(defaults.webFetchEnabled, fetchSettings)
		}
	}
	return defaults, nil
}

func webFetchBackendFromEntry(h *handler, ctx context.Context, id string, entry map[string]any, allowPrivate bool) (webFetchBackend, bool) {
	if enabled, ok := entry["enabled"].(bool); ok && !enabled {
		return webFetchBackend{}, false
	}
	backend := webFetchBackend{
		ID:                id,
		AllowPrivateHosts: allowPrivate,
		APIKey:            strings.TrimSpace(mapStringValue(entry["apiKey"])),
		BaseURL:           strings.TrimSuffix(strings.TrimSpace(mapStringValue(entry["baseUrl"])), "/"),
	}
	slots, _ := extractWebEntrySlots(entry)
	switch id {
	case "native":
		if backend.APIKey == "" && backend.BaseURL == "" && len(slots) > 0 {
			backend.APIKey = slots[0].apiKey
			backend.BaseURL = slots[0].baseURL
		}
	case "jina-reader":
		if backend.APIKey == "" && backend.BaseURL == "" && len(slots) > 0 {
			chosen := slots[0]
			for _, slot := range slots {
				if slot.apiKey != "" || slot.baseURL != "" {
					chosen = slot
					break
				}
			}
			backend.APIKey = chosen.apiKey
			backend.BaseURL = chosen.baseURL
		}
		var platformEndpoint string
		if h != nil {
			platformEndpoint = h.platformServiceEndpoint(ctx, id)
		}
		if backend.BaseURL == "" && platformEndpoint != "" {
			backend.BaseURL = platformEndpoint
			backend.PlatformManaged = true
		}
		backend.BaseURL = firstNonEmpty(backend.BaseURL, "https://r.jina.ai")
	case "firecrawl":
		if backend.APIKey == "" && backend.BaseURL == "" {
			for _, slot := range slots {
				if slot.apiKey != "" || slot.baseURL != "" || slot.usePlatform {
					backend.APIKey = slot.apiKey
					backend.BaseURL = slot.baseURL
					break
				}
			}
		}
		var platformEndpoint string
		if h != nil {
			platformEndpoint = h.platformServiceEndpoint(ctx, id)
		}
		if backend.BaseURL == "" && platformEndpoint != "" {
			backend.BaseURL = platformEndpoint
			backend.PlatformManaged = true
		}
		if backend.BaseURL == "" && backend.APIKey != "" {
			backend.BaseURL = "https://api.firecrawl.dev"
		}
		if backend.BaseURL == "" {
			return webFetchBackend{}, false
		}
	case "crawl4ai":
		if backend.BaseURL == "" {
			for _, slot := range slots {
				if slot.baseURL != "" {
					backend.BaseURL = slot.baseURL
					if backend.APIKey == "" {
						backend.APIKey = slot.apiKey
					}
					break
				}
				if slot.usePlatform && h != nil {
					if ep := h.platformServiceEndpoint(ctx, id); ep != "" {
						backend.BaseURL = ep
						backend.PlatformManaged = true
						break
					}
				}
			}
		}
		var platformEndpoint string
		if h != nil {
			platformEndpoint = h.platformServiceEndpoint(ctx, id)
		}
		if backend.BaseURL == "" && platformEndpoint != "" {
			backend.BaseURL = platformEndpoint
			backend.PlatformManaged = true
		}
		if backend.BaseURL == "" {
			return webFetchBackend{}, false
		}
	default:
		return webFetchBackend{}, false
	}
	return backend, true
}

func (h *handler) effectiveWeb(ctx context.Context, tenant, spaceID, agentID string) (effectiveWebConfig, error) {
	out := effectiveWebConfig{searchChoices: []map[string]any{}, fetchChoices: []map[string]any{}, searchSource: "tenant", fetchSource: "tenant"}
	space, err := h.store.GetSpace(ctx, tenant, spaceID)
	if err != nil {
		return out, err
	}
	if agentID != "" {
		agent, err := h.store.GetAgent(ctx, tenant, agentID)
		if err != nil {
			return out, err
		}
		if agent.SpaceID != spaceID {
			return out, ErrNotFound
		}
	}
	providers := nestedMap(configMap(space.Config), "providers")
	out.spaceEnabled = spaceWebEnabled(providers)
	platform := h.platformWebToolDefaults(ctx)
	searchSettings, err := h.tenantWebSetting(ctx, tenant, "web-search")
	if err != nil {
		return out, err
	}
	fetchSettings, err := h.tenantWebSetting(ctx, tenant, "web-fetch")
	if err != nil {
		return out, err
	}
	if !out.spaceEnabled {
		out.searchEnabled = false
		out.fetchEnabled = false
	} else {
		out.searchEnabled = narrowedEnabled(platform.webSearchEnabled, searchSettings)
		out.fetchEnabled = narrowedEnabled(platform.webFetchEnabled, fetchSettings)
	}
	engines := nestedMap(searchSettings, "engines")
	configured := map[string]webSearchEngine{}
	for _, id := range webSearchEngineIDs {
		entry := nestedMap(engines, id)
		if engine, ok := webSearchEngineFromEntry(h, ctx, id, entry); ok {
			// Keyless Jina must still be explicitly configured; never invent an engine
			// absent from settings. A real platform SearXNG endpoint is usable though.
			if len(entry) == 0 && !(id == "searxng" && engine.BaseURL != "") {
				continue
			}
			configured[id] = engine
			out.searchChoices = append(out.searchChoices, map[string]any{"id": id, "name": id, "configured": true})
		}
	}
	selectedSearch := firstNonEmpty(platform.searchEngine, mapStringValue(searchSettings["defaultEngine"]))
	if selectedSearch == "auto" {
		selectedSearch = ""
	}
	if selectedSearch == "" {
		for _, id := range webSearchEngineIDs {
			if _, ok := configured[id]; ok {
				selectedSearch = id
				break
			}
		}
	}
	out.searchDefault = selectedSearch
	if platform.searchEngine != "" {
		out.searchSource = "platform"
	}
	var ok bool
	out.search, ok = configured[selectedSearch]
	out.searchConfigured = ok
	if selectedSearch != "" {
		out.search.ID = selectedSearch
	}
	if !ok {
		out.searchErr = errors.New("web search is not configured")
	}
	if !out.searchEnabled {
		out.searchErr = errors.New("web search is disabled for this agent")
	}
	backends := nestedMap(fetchSettings, "backends")
	available := map[string]webFetchBackend{}
	allowPrivate := mapBoolValue(fetchSettings["allowPrivateHosts"]) && h.deps != nil && !h.deps.MultiTenant && h.deps.AllowPrivateProviders()
	for _, id := range []string{"native", "jina-reader", "firecrawl", "crawl4ai"} {
		entry := nestedMap(backends, id)
		backend, configuredBackend := webFetchBackendFromEntry(h, ctx, id, entry, allowPrivate)
		if !configuredBackend {
			continue
		}
		available[id] = backend
		out.fetchChoices = append(out.fetchChoices, map[string]any{"id": id, "name": id, "configured": true})
	}
	selectedFetch := firstNonEmpty(platform.fetchBackend, mapStringValue(fetchSettings["defaultBackend"]), "native")
	if selectedFetch == "auto" {
		selectedFetch = "native"
	}
	out.fetchDefault = selectedFetch
	if platform.fetchBackend != "" {
		out.fetchSource = "platform"
	}
	out.fetch, ok = available[selectedFetch]
	out.fetchConfigured = ok
	out.fetch.ID = selectedFetch
	if !ok {
		out.fetchErr = fmt.Errorf("web fetch backend %q is not configured", selectedFetch)
	}
	if !out.fetchEnabled {
		out.fetchErr = errors.New("web fetch is disabled for this agent")
	}
	return out, nil
}

func (h *handler) webProviderOptions(ctx context.Context, tenant, space, agent string) (map[string]any, error) {
	cfg, err := h.effectiveWeb(ctx, tenant, space, agent)
	if err != nil {
		return nil, err
	}
	status := func(enabled bool, err error) string {
		if !enabled {
			return "disabled"
		}
		if err != nil {
			return "unconfigured"
		}
		return "ready"
	}
	search := map[string]any{
		"instanceId":              "builtin:web-search",
		"status":                  status(cfg.searchEnabled, cfg.searchErr),
		"configured":              cfg.searchConfigured,
		"source":                  cfg.searchSource,
		"engines":                 cfg.searchChoices,
		"tenantDefaultEngine":     cfg.searchDefault,
		"tenantDefaultEngineName": cfg.searchDefault,
		"effective":               map[string]any{"enabled": cfg.searchEnabled, "defaultEngine": cfg.search.ID},
		"space":                   map[string]any{"enabled": cfg.searchEnabled, "defaultEngine": nil},
		"agent":                   map[string]any{"enabled": cfg.searchEnabled, "defaultEngine": nil},
	}
	fetch := map[string]any{
		"instanceId":               "builtin:web-fetch",
		"status":                   status(cfg.fetchEnabled, cfg.fetchErr),
		"configured":               cfg.fetchConfigured,
		"source":                   cfg.fetchSource,
		"backends":                 cfg.fetchChoices,
		"tenantDefaultBackend":     cfg.fetchDefault,
		"tenantDefaultBackendName": cfg.fetchDefault,
		"effective":                map[string]any{"enabled": cfg.fetchEnabled, "defaultBackend": cfg.fetch.ID},
		"space":                    map[string]any{"enabled": cfg.fetchEnabled, "defaultBackend": nil},
		"agent":                    map[string]any{"enabled": cfg.fetchEnabled, "defaultBackend": nil},
	}
	web := map[string]any{
		"enabled":          cfg.spaceEnabled,
		"searchReady":      cfg.searchEnabled && cfg.searchErr == nil,
		"fetchReady":       cfg.fetchEnabled && cfg.fetchErr == nil,
		"searchConfigured": cfg.searchConfigured,
		"fetchConfigured":  cfg.fetchConfigured,
		"defaultEngine":    cfg.searchDefault,
		"defaultBackend":   cfg.fetchDefault,
	}
	return map[string]any{"web": web, "webSearch": search, "webFetch": fetch}, nil
}

func mergeWebProviderPatch(providers, patch map[string]any) error {
	if rawWeb, hasWeb := patch["web"]; hasWeb {
		if rawWeb == nil {
			delete(providers, "web")
			delete(providers, "webSearch")
			delete(providers, "webFetch")
			return nil
		}
		fields, ok := rawWeb.(map[string]any)
		if !ok {
			return errors.New("web must be an object")
		}
		var nextEnabled *bool
		clearWeb := false
		for field, v := range fields {
			switch field {
			case "enabled":
				if v == nil {
					clearWeb = true
					continue
				}
				b, ok := v.(bool)
				if !ok {
					return errors.New("enabled must be boolean")
				}
				nextEnabled = &b
			case "defaultEngine", "defaultBackend", "allowPrivateHosts":
			default:
				return fmt.Errorf("unsupported web field %s", field)
			}
		}
		delete(providers, "webSearch")
		delete(providers, "webFetch")
		if nextEnabled != nil {
			providers["web"] = map[string]any{"enabled": *nextEnabled}
		} else if clearWeb {
			delete(providers, "web")
		}
		return nil
	}

	touched := false
	hasEnabled := false
	hasFalse := false
	cleared := false
	for _, key := range []string{"webSearch", "webFetch"} {
		value, ok := patch[key]
		if !ok {
			continue
		}
		touched = true
		if value == nil {
			cleared = true
			continue
		}
		fields, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("%s must be an object", key)
		}
		for field, v := range fields {
			if v == nil {
				if field == "enabled" {
					cleared = true
				}
				continue
			}
			switch field {
			case "enabled":
				b, ok := v.(bool)
				if !ok {
					return fmt.Errorf("%s must be boolean", field)
				}
				hasEnabled = true
				if !b {
					hasFalse = true
				}
			case "allowPrivateHosts":
				if _, ok := v.(bool); !ok {
					return fmt.Errorf("%s must be boolean", field)
				}
			case "defaultEngine", "defaultBackend":
				if _, ok := v.(string); !ok {
					return fmt.Errorf("%s must be string or null", field)
				}
			default:
				return fmt.Errorf("unsupported %s field %s", key, field)
			}
		}
	}
	if !touched {
		return nil
	}
	delete(providers, "webSearch")
	delete(providers, "webFetch")
	if hasEnabled {
		providers["web"] = map[string]any{"enabled": !hasFalse}
	} else if cleared {
		delete(providers, "web")
	}
	return nil
}

func (h *handler) mergeSpaceWebProviders(ctx context.Context, tenant, space string, patch map[string]any) error {
	_, err := h.store.mutateSpaceConfig(ctx, tenant, space, func(cfg map[string]any) error {
		providers := nestedMap(cfg, "providers")
		if err := mergeWebProviderPatch(providers, patch); err != nil {
			return err
		}
		cfg["providers"] = providers
		return nil
	})
	return err
}

func (h *handler) webToolAvailability(ctx context.Context, tenant, space, agent string) (bool, bool) {
	cfg, err := h.effectiveWeb(ctx, tenant, space, agent)
	if err != nil {
		return false, false
	}
	return cfg.searchEnabled && cfg.searchErr == nil, cfg.fetchEnabled && cfg.fetchErr == nil
}
