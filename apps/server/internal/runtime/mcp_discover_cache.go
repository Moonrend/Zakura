// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"sync"
	"time"
)

// Server capabilities (server/discover, or initialize for older servers) are
// cached per instance and endpoint with the server's ttlMs, so extension
// checks cost nothing on the call path.

const (
	mcpDiscoverDefaultTTL = 5 * time.Minute
	mcpDiscoverMinTTL     = 30 * time.Second
	mcpDiscoverMaxTTL     = time.Hour
	mcpDiscoverFailTTL    = 30 * time.Second
)

type mcpServerCaps struct {
	Version      string
	Capabilities map[string]any
	err          error
	expires      time.Time
}

func (c *mcpServerCaps) extension(id string) (map[string]any, bool) {
	if c == nil {
		return nil, false
	}
	extensions, _ := c.Capabilities["extensions"].(map[string]any)
	settings, ok := extensions[id].(map[string]any)
	return settings, ok
}

func (c *mcpServerCaps) has(capability string) bool {
	if c == nil {
		return false
	}
	_, ok := c.Capabilities[capability].(map[string]any)
	return ok
}

var mcpDiscoverCache = struct {
	sync.Mutex
	m     map[string]*mcpServerCaps
	locks map[string]*sync.Mutex
}{m: map[string]*mcpServerCaps{}, locks: map[string]*sync.Mutex{}}

func mcpDiscoverKey(inst mcpInstance) string {
	var cfg struct {
		URL string `json:"url"`
	}
	_ = json.Unmarshal(inst.Config, &cfg)
	return inst.ID + "\x00" + cfg.URL
}

// mcpServerCapabilities returns the cached capabilities of an instance,
// discovering them at most once per ttl (concurrent callers share one probe).
func (h *handler) mcpServerCapabilities(ctx context.Context, inst mcpInstance) (*mcpServerCaps, error) {
	key := mcpDiscoverKey(inst)
	mcpDiscoverCache.Lock()
	if c := mcpDiscoverCache.m[key]; c != nil && time.Now().Before(c.expires) {
		mcpDiscoverCache.Unlock()
		return c, c.err
	}
	lock := mcpDiscoverCache.locks[key]
	if lock == nil {
		lock = &sync.Mutex{}
		mcpDiscoverCache.locks[key] = lock
	}
	mcpDiscoverCache.Unlock()
	lock.Lock()
	defer lock.Unlock()
	mcpDiscoverCache.Lock()
	if c := mcpDiscoverCache.m[key]; c != nil && time.Now().Before(c.expires) {
		mcpDiscoverCache.Unlock()
		return c, c.err
	}
	mcpDiscoverCache.Unlock()
	raw, err := h.mcpRPC(ctx, inst, "initialize", nil)
	entry := &mcpServerCaps{err: err, expires: time.Now().Add(mcpDiscoverFailTTL)}
	if err == nil {
		var info struct {
			ProtocolVersion string         `json:"protocolVersion"`
			Capabilities    map[string]any `json:"capabilities"`
			TTLMs           *int64         `json:"ttlMs"`
		}
		_ = json.Unmarshal(raw, &info)
		ttl := mcpDiscoverDefaultTTL
		if info.TTLMs != nil {
			ttl = time.Duration(*info.TTLMs) * time.Millisecond
		}
		ttl = min(max(ttl, mcpDiscoverMinTTL), mcpDiscoverMaxTTL)
		entry = &mcpServerCaps{Version: info.ProtocolVersion, Capabilities: info.Capabilities, expires: time.Now().Add(ttl)}
		if entry.Capabilities == nil {
			entry.Capabilities = map[string]any{}
		}
	}
	mcpDiscoverCache.Lock()
	if len(mcpDiscoverCache.m) > 4096 {
		mcpDiscoverCache.m = map[string]*mcpServerCaps{}
	}
	mcpDiscoverCache.m[key] = entry
	mcpDiscoverCache.Unlock()
	return entry, entry.err
}
