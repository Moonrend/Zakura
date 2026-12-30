// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"gorm.io/gorm/clause"
)

// Per-instance tools/list cache. Every consumer (Zakura's /mcp and the ACP
// gateway, agent runs, inventory and capability pages) reads the raw upstream
// list through it and applies the caller's policy afterwards; filtered results
// are never cached.
//
//   - Keyed by instance and the hash of its config_json and secret_json, so a
//     reconfigured or reconnected instance never serves its old list (an
//     OAuth token refresh rekeys the entry instead of dropping it).
//   - Fresh for the server's ttlMs (clamped), then stale-while-revalidate:
//     the stale list is served at once and refreshed in the background,
//     single-flight per instance. notifications/tools/list_changed marks it
//     stale.
//   - A cold miss waits at most mcpToolsColdWait; the fetch then continues in
//     the background. Failures keep serving the last good list.
//   - Recently used lists are refreshed ahead of expiry, instances are warmed
//     when they start, and the last good list is persisted (in
//     mcp_tool_list_cache) so a restarted server
//     serves it immediately.
//
// Keys are HMACs with the server secret; plain hashes of secret_json are
// never stored.

const (
	mcpToolsDefaultTTL   = 5 * time.Minute
	mcpToolsMinTTL       = 30 * time.Second
	mcpToolsMaxTTL       = time.Hour
	mcpToolsFetchTimeout = 30 * time.Second
	mcpToolsPageTimeout  = 10 * time.Second
	mcpToolsFailBackoff  = 30 * time.Second
)

var (
	// mcpToolsColdWait bounds how long a caller waits for an uncached list.
	mcpToolsColdWait = 1500 * time.Millisecond
	// The warmer refreshes lists used within mcpToolsWarmIdle that expire
	// within mcpToolsWarmLead; it runs every mcpToolsWarmInterval.
	mcpToolsWarmInterval = 15 * time.Second
	mcpToolsWarmLead     = 45 * time.Second
	mcpToolsWarmIdle     = 15 * time.Minute
)

var errMCPToolsPending = errors.New("MCP tools/list is still loading")

type mcpToolsEntry struct {
	mu         sync.Mutex
	tenant, id string
	configHash string
	secretHash string
	tools      []map[string]any // nil: nothing cached for these hashes
	expires    time.Time
	fetched    time.Time
	digest     string
	// watchers revalidate the list every maxAge and are woken when it
	// changes; guarded by mu.
	watchers      map[*mcpToolsWatcher]struct{}
	lastUsed      time.Time
	inflight      chan struct{}
	lastErr       error
	retryAfter    time.Time
	persistLoaded bool
	h             *handler
}

var mcpToolsCache = struct {
	sync.Mutex
	m    map[string]*mcpToolsEntry
	once sync.Once
}{m: map[string]*mcpToolsEntry{}}

// mcpKeyedHash is an HMAC with the server secret, so stored cache keys cannot
// be used to test guesses of an instance's config or credentials.
func mcpKeyedHash(h *handler, parts ...string) string {
	mac := hmac.New(sha256.New, h.deps.Secret)
	mac.Write([]byte("zakura-mcp-tools-cache"))
	for _, part := range parts {
		mac.Write([]byte{0})
		mac.Write([]byte(part))
	}
	return hex.EncodeToString(mac.Sum(nil))
}

func mcpToolsCacheKey(h *handler, id string) string {
	// The handler's store distinguishes deployments sharing a process (tests).
	return storeKey(h) + "\x00" + id
}

func storeKey(h *handler) string { return fmt.Sprintf("%p", h.store) }

// mcpDeepCopy copies decoded JSON so callers may mutate their copy.
func mcpDeepCopy(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			out[k] = mcpDeepCopy(item)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = mcpDeepCopy(item)
		}
		return out
	default:
		return v
	}
}

func mcpCopyTools(tools []map[string]any) []map[string]any {
	out := make([]map[string]any, len(tools))
	for i, tool := range tools {
		out[i] = mcpDeepCopy(tool).(map[string]any)
	}
	return out
}

func (h *handler) mcpToolsEntryFor(inst mcpInstance) *mcpToolsEntry {
	mcpToolsCache.once.Do(func() { go mcpToolsWarmLoop() })
	key := mcpToolsCacheKey(h, inst.ID)
	mcpToolsCache.Lock()
	defer mcpToolsCache.Unlock()
	e := mcpToolsCache.m[key]
	if e == nil {
		e = &mcpToolsEntry{tenant: inst.TenantID, id: inst.ID, h: h}
		mcpToolsCache.m[key] = e
	}
	return e
}

// staleLocked reports whether the list should be revalidated: past the
// server's ttl, or older than the shortest interval of its watchers (which
// is not subject to the ttl floor).
func (e *mcpToolsEntry) staleLocked(now time.Time) bool {
	if !now.Before(e.expires) {
		return true
	}
	for w := range e.watchers {
		if now.Sub(e.fetched) >= w.maxAge {
			return true
		}
	}
	return false
}

// listMCPToolDefinitions returns an instance's tools from the cache (see the
// file comment). Callers get their own copy.
func (h *handler) listMCPToolDefinitions(ctx context.Context, inst mcpInstance) ([]map[string]any, error) {
	if _, appOnly := ctx.Value(mcpAppToolsKey{}).(bool); appOnly || inst.ID == "" || inst.TenantID == "" {
		return h.fetchMCPToolDefinitions(ctx, inst)
	}
	e := h.mcpToolsEntryFor(inst)

	configHash, secretHash := mcpKeyedHash(h, inst.ID, string(inst.Config)), mcpKeyedHash(h, inst.ID, string(inst.Secret))
	now := time.Now()
	e.mu.Lock()
	if e.configHash != configHash || e.secretHash != secretHash {
		// Reconfigured or reconnected: forget the old list entirely.
		e.configHash, e.secretHash, e.tools, e.expires, e.persistLoaded, e.lastErr, e.retryAfter = configHash, secretHash, nil, time.Time{}, false, nil, time.Time{}
	}
	e.lastUsed = now
	if e.tools == nil && !e.persistLoaded {
		e.persistLoaded = true
		if tools, ok := h.loadPersistedMCPTools(ctx, inst, configHash, secretHash); ok {
			e.tools, e.expires = tools, time.Time{} // stale: revalidate now
		}
	}
	if e.tools != nil {
		tools := mcpCopyTools(e.tools)
		if e.staleLocked(now) && e.inflight == nil && !now.Before(e.retryAfter) {
			e.startFetchLocked(inst)
		}
		e.mu.Unlock()
		return tools, nil
	}
	wait := e.inflight
	if wait == nil {
		if now.Before(e.retryAfter) {
			err := e.lastErr
			e.mu.Unlock()
			return nil, err
		}
		wait = e.startFetchLocked(inst)
	}
	e.mu.Unlock()

	timer := time.NewTimer(mcpToolsColdWait)
	defer timer.Stop()
	select {
	case <-wait:
	case <-timer.C:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.tools != nil && e.configHash == configHash && e.secretHash == secretHash {
		return mcpCopyTools(e.tools), nil
	}
	if e.lastErr != nil {
		return nil, e.lastErr
	}
	slog.Warn("mcp: tools/list not ready in time; answering without this server's tools", "instance", inst.ID, "wait", mcpToolsColdWait)
	return nil, errMCPToolsPending
}

// startFetchLocked starts the single background fetch for the entry's current
// hashes. The fetch is detached from the caller and bounded on its own.
func (e *mcpToolsEntry) startFetchLocked(inst mcpInstance) chan struct{} {
	done := make(chan struct{})
	e.inflight = done
	configHash, secretHash, h := e.configHash, e.secretHash, e.h
	go func() {
		defer close(done)
		ctx, cancel := context.WithTimeout(h.deps.RunContext(), mcpToolsFetchTimeout)
		defer cancel()
		tools, ttl, err := h.fetchMCPToolPages(ctx, inst)
		e.mu.Lock()
		defer e.mu.Unlock()
		e.inflight = nil
		if e.configHash != configHash || e.secretHash != secretHash {
			return // the instance changed while fetching
		}
		if err != nil {
			e.lastErr, e.retryAfter = err, time.Now().Add(mcpToolsFailBackoff)
			if e.tools != nil {
				slog.Warn("mcp: tools/list refresh failed; serving the last good list", "instance", inst.ID, "error", err)
			} else {
				slog.Warn("mcp: tools/list failed", "instance", inst.ID, "error", err)
			}
			return
		}
		digest := mcpToolsDigest(tools)
		changed := digest != e.digest
		e.tools, e.expires, e.fetched, e.digest, e.lastErr, e.retryAfter = tools, time.Now().Add(ttl), time.Now(), digest, nil, time.Time{}
		if changed {
			for w := range e.watchers {
				w.notify()
			}
		}
		go h.persistMCPTools(inst, configHash, secretHash, tools, ttl)
	}()
	return done
}

// fetchMCPToolDefinitions reads every page from the upstream, uncached.
func (h *handler) fetchMCPToolDefinitions(ctx context.Context, inst mcpInstance) ([]map[string]any, error) {
	tools, _, err := h.fetchMCPToolPages(ctx, inst)
	return tools, err
}

// Both consumers read every upstream page. A compressed downstream surface must
// not make tools after the upstream's first page undiscoverable.
func (h *handler) fetchMCPToolPages(ctx context.Context, inst mcpInstance) ([]map[string]any, time.Duration, error) {
	tools := []map[string]any{}
	cursor := ""
	seen := map[string]bool{}
	names := map[string]bool{}
	hasCursor := false
	ttl := time.Duration(-1)
	for page := 0; page < 100; page++ {
		params := map[string]any{}
		if hasCursor {
			params["cursor"] = cursor
		}
		callCtx, cancel := context.WithTimeout(ctx, mcpToolsPageTimeout)
		raw, err := h.mcpRPC(callCtx, inst, "tools/list", params)
		cancel()
		if err != nil {
			return nil, 0, err
		}
		var response struct {
			Tools      []map[string]any `json:"tools"`
			NextCursor *string          `json:"nextCursor"`
			TTLMs      *int64           `json:"ttlMs"`
		}
		if err := json.Unmarshal(raw, &response); err != nil {
			return nil, 0, err
		}
		if response.TTLMs != nil && *response.TTLMs >= 0 {
			if pageTTL := time.Duration(*response.TTLMs) * time.Millisecond; ttl < 0 || pageTTL < ttl {
				ttl = pageTTL
			}
		}
		for _, tool := range response.Tools {
			name, _ := tool["name"].(string)
			if !names[name] {
				names[name] = true
				tools = append(tools, tool)
			}
		}
		// An absent nextCursor ends the list; "" is a valid cursor. Older
		// servers used "" to mean the end, so a repeated "" ends it too.
		if response.NextCursor == nil {
			return tools, mcpToolsTTL(ttl), nil
		}
		next := *response.NextCursor
		if seen[next] {
			if next == "" {
				return tools, mcpToolsTTL(ttl), nil
			}
			return nil, 0, errors.New("MCP tools/list repeated its cursor")
		}
		seen[next] = true
		cursor = next
		hasCursor = true
	}
	return nil, 0, errors.New("MCP tools/list exceeds page limit")
}

func mcpToolsTTL(ttl time.Duration) time.Duration {
	if ttl < 0 {
		return mcpToolsDefaultTTL
	}
	return min(max(ttl, mcpToolsMinTTL), mcpToolsMaxTTL)
}

// invalidateMCPTools marks an instance's list stale (served while refreshed),
// e.g. after notifications/tools/list_changed.
func invalidateMCPTools(instanceID string) {
	mcpToolsCache.Lock()
	defer mcpToolsCache.Unlock()
	for key, e := range mcpToolsCache.m {
		if e.id == instanceID || key == instanceID {
			e.mu.Lock()
			e.expires = time.Time{}
			e.retryAfter = time.Time{}
			e.mu.Unlock()
		}
	}
}

// rekeyMCPToolsSecret keeps the list across a credential rotation that does
// not change the connection (an OAuth refresh).
func rekeyMCPToolsSecret(h *handler, instanceID string, oldSecret, newSecret json.RawMessage) {
	mcpToolsCache.Lock()
	e := mcpToolsCache.m[mcpToolsCacheKey(h, instanceID)]
	mcpToolsCache.Unlock()
	if e == nil {
		return
	}
	e.mu.Lock()
	if e.secretHash == mcpKeyedHash(h, instanceID, string(oldSecret)) {
		e.secretHash = mcpKeyedHash(h, instanceID, string(newSecret))
	}
	e.mu.Unlock()
}

// warmMCPTools refreshes an instance's list in the background (on start).
func (h *handler) warmMCPTools(tenant, id string) {
	go func() {
		ctx, cancel := context.WithTimeout(h.deps.RunContext(), mcpToolsFetchTimeout)
		defer cancel()
		inst, err := h.getMCPInstance(ctx, tenant, id)
		if err != nil {
			return
		}
		invalidateMCPTools(id)
		_, _ = h.listMCPToolDefinitions(context.WithoutCancel(ctx), inst)
	}()
}

// mcpToolsWarmLoop refreshes recently used lists before they expire and
// drops idle entries from memory (the persisted copy remains).
func mcpToolsWarmLoop() {
	for {
		time.Sleep(mcpToolsWarmInterval)
		mcpToolsWarmOnce()
	}
}

func mcpToolsWarmOnce() {
	now := time.Now()
	mcpToolsCache.Lock()
	entries := make([]*mcpToolsEntry, 0, len(mcpToolsCache.m))
	for key, e := range mcpToolsCache.m {
		e.mu.Lock()
		idle := now.Sub(e.lastUsed) > mcpToolsWarmIdle && len(e.watchers) == 0
		e.mu.Unlock()
		if idle || e.h.deps.RunContext().Err() != nil {
			delete(mcpToolsCache.m, key)
			continue
		}
		entries = append(entries, e)
	}
	mcpToolsCache.Unlock()
	for _, e := range entries {
		e.mu.Lock()
		due := e.tools != nil && e.inflight == nil && !now.Before(e.retryAfter) && e.expires.Sub(now) < mcpToolsWarmLead
		h, tenant, id := e.h, e.tenant, e.id
		e.mu.Unlock()
		if !due {
			continue
		}
		ctx, cancel := context.WithTimeout(h.deps.RunContext(), 5*time.Second)
		inst, err := h.getMCPInstance(ctx, tenant, id)
		cancel()
		if err != nil {
			continue
		}
		e.mu.Lock()
		if e.configHash == mcpKeyedHash(h, inst.ID, string(inst.Config)) && e.secretHash == mcpKeyedHash(h, inst.ID, string(inst.Secret)) && e.inflight == nil {
			e.startFetchLocked(inst)
		}
		e.mu.Unlock()
	}
}

// The last good list is kept in mcp_tool_list_cache (migration 52), one row
// per tenant and instance, deleted with the instance. cache_key is a keyed
// hash of the config and credential hashes; a row for another key is ignored.

func (h *handler) persistMCPTools(inst mcpInstance, configHash, secretHash string, tools []map[string]any, ttl time.Duration) {
	ctx, cancel := context.WithTimeout(h.deps.RunContext(), 5*time.Second)
	defer cancel()
	raw, err := json.Marshal(tools)
	if err != nil || len(raw) > 8<<20 {
		return
	}
	row := map[string]any{"tenant_id": inst.TenantID, "instance_id": inst.ID, "cache_key": mcpKeyedHash(h, configHash, secretHash), "tools_json": string(raw), "ttl_ms": ttl.Milliseconds(), "fetched_at": runtimeTimeString(h.store.now())}
	if err := h.deps.Gorm.WithContext(ctx).Table("mcp_tool_list_cache").Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}, {Name: "instance_id"}}, DoUpdates: clause.AssignmentColumns([]string{"cache_key", "tools_json", "ttl_ms", "fetched_at"})}).Create(row).Error; err != nil {
		slog.Warn("mcp: persisting tools/list failed", "instance", inst.ID, "error", err)
	}
}

func (h *handler) loadPersistedMCPTools(ctx context.Context, inst mcpInstance, configHash, secretHash string) ([]map[string]any, bool) {
	var row struct {
		CacheKey  string `gorm:"column:cache_key"`
		ToolsJSON string `gorm:"column:tools_json"`
	}
	if err := h.deps.Gorm.WithContext(ctx).Table("mcp_tool_list_cache").Select("cache_key,tools_json").Where("tenant_id=? AND instance_id=?", inst.TenantID, inst.ID).Take(&row).Error; err != nil {
		return nil, false
	}
	if !hmac.Equal([]byte(row.CacheKey), []byte(mcpKeyedHash(h, configHash, secretHash))) {
		return nil, false
	}
	var tools []map[string]any
	if json.Unmarshal([]byte(row.ToolsJSON), &tools) != nil || tools == nil {
		return nil, false
	}
	return tools, true
}

func mcpToolsDigest(tools []map[string]any) string {
	raw, _ := json.Marshal(tools)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// mcpToolsWatcher is a catalog stream's interest in a set of instances: the
// cache revalidates their lists at least every maxAge (through the normal
// single-flight fetch) and wakes the watcher when a list changes.
type mcpToolsWatcher struct {
	maxAge  time.Duration
	wake    chan struct{}
	mu      sync.Mutex
	entries map[*mcpToolsEntry]struct{}
}

func newMCPToolsWatcher(maxAge time.Duration) *mcpToolsWatcher {
	return &mcpToolsWatcher{maxAge: maxAge, wake: make(chan struct{}, 1), entries: map[*mcpToolsEntry]struct{}{}}
}

func (w *mcpToolsWatcher) notify() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// cover sets the instances the watcher follows.
func (w *mcpToolsWatcher) cover(h *handler, instances []mcpInstance) {
	next := map[*mcpToolsEntry]struct{}{}
	for _, inst := range instances {
		if inst.ID != "" && inst.TenantID != "" {
			next[h.mcpToolsEntryFor(inst)] = struct{}{}
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for e := range w.entries {
		if _, keep := next[e]; !keep {
			e.mu.Lock()
			delete(e.watchers, w)
			e.mu.Unlock()
		}
	}
	for e := range next {
		if _, had := w.entries[e]; !had {
			e.mu.Lock()
			if e.watchers == nil {
				e.watchers = map[*mcpToolsWatcher]struct{}{}
			}
			e.watchers[w] = struct{}{}
			e.mu.Unlock()
		}
	}
	w.entries = next
}

func (w *mcpToolsWatcher) close() { w.cover(nil, nil) }
