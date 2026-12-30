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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

// mcpToolsUpstream serves tools/list after delay (adjustable) and counts lists.
type mcpToolsUpstream struct {
	*httptest.Server
	lists  atomic.Int32
	delay  atomic.Int64 // nanoseconds
	fail   atomic.Bool
	prefix atomic.Value
}

func newMCPToolsUpstream(t *testing.T, prefix string, delay time.Duration) *mcpToolsUpstream {
	u := &mcpToolsUpstream{}
	u.delay.Store(int64(delay))
	u.prefix.Store(prefix)
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req mcpTestRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Method != "tools/list" {
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}})
			return
		}
		u.lists.Add(1)
		select {
		case <-time.After(time.Duration(u.delay.Load())):
		case <-r.Context().Done():
			return
		}
		if u.fail.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		name := u.prefix.Load().(string)
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"ttlMs": 60000, "tools": []any{
			map[string]any{"name": name + "_read", "inputSchema": map[string]any{"type": "object"}},
			map[string]any{"name": name + "_write"},
		}}})
	}))
	t.Cleanup(u.Close)
	return u
}

type mcpCacheFixture struct {
	d     *appdeps.Dependencies
	h     *handler
	p     httpx.Principal
	space string
}

func newMCPCacheFixture(t *testing.T, upstreams map[string]*mcpToolsUpstream) mcpCacheFixture {
	t.Helper()
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	store := NewStore(d)
	space, _ := store.CreateSpace(context.Background(), "tenant", Space{Name: "S", WorkspaceKind: "local"})
	now := d.Clock()
	for id, up := range upstreams {
		config, _ := json.Marshal(map[string]any{"url": up.URL, "exposure": "direct"})
		if _, err := d.DB.Exec(`INSERT INTO component_instances(id,tenant_id,component_type,component_ref,name,config_json,secret_json,status,created_at,updated_at) VALUES(?,?,'mcp',?,?,?,'{}','ready',?,?)`, id, "tenant", id, id, string(config), now, now); err != nil {
			t.Fatal(err)
		}
		if _, err := d.DB.Exec(`INSERT INTO agent_bindings(id,tenant_id,space_id,agent_id,instance_id,created_at) VALUES(?,?,?,NULL,?,?)`, d.NewID(), "tenant", space.ID, id, now); err != nil {
			t.Fatal(err)
		}
	}
	return mcpCacheFixture{d: d, h: mcpCacheHandler(d, store), p: httpx.Principal{TenantID: "tenant", UserID: "user-a", Role: "owner", SpaceID: space.ID}, space: space.ID}
}

// mcpCacheHandler is a fresh handler on the same database: a server restart
// as far as in-memory caches are concerned.
func mcpCacheHandler(d *appdeps.Dependencies, store *Store) *handler {
	if store == nil {
		store = NewStore(d)
	}
	h := &handler{deps: d, store: store}
	h.service = NewService(store)
	h.hub = newRunnerHub(d)
	return h
}

func (f mcpCacheFixture) gatewayToolNames(t *testing.T, h *handler) ([]string, time.Duration) {
	t.Helper()
	started := time.Now()
	req := httptest.NewRequest(http.MethodPost, "/mcp?tools=expanded", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`))
	req = req.WithContext(httpx.WithPrincipal(req.Context(), f.p))
	init := httptest.NewRecorder()
	initReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`))
	h.mcpServer(init, initReq.WithContext(httpx.WithPrincipal(initReq.Context(), f.p)))
	req.Header.Set("Mcp-Session-Id", init.Header().Get("Mcp-Session-Id"))
	rec := httptest.NewRecorder()
	h.mcpServer(rec, req)
	elapsed := time.Since(started)
	var out struct {
		Result struct {
			Tools []map[string]any `json:"tools"`
		} `json:"result"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	names := []string{}
	for _, tool := range out.Result.Tools {
		if name, _ := tool["name"].(string); strings.HasPrefix(name, "mcp__") {
			names = append(names, name)
		}
	}
	return names, elapsed
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestMCPToolsCacheSlowUpstreamColdWarmAndRestart(t *testing.T) {
	fast := newMCPToolsUpstream(t, "fast", 0)
	slow := newMCPToolsUpstream(t, "slow", 3*time.Second)
	f := newMCPCacheFixture(t, map[string]*mcpToolsUpstream{"fastsrv": fast, "slowsrv": slow})

	cold, coldTook := f.gatewayToolNames(t, f.h)
	if coldTook > mcpToolsColdWait+700*time.Millisecond || len(cold) != 2 || !strings.Contains(strings.Join(cold, ","), "fast_read") {
		t.Fatalf("cold: one slow upstream blocked the list: %v in %v", cold, coldTook)
	}
	waitFor(t, "slow list in the background", func() bool { return slow.lists.Load() == 1 && mcpCacheHas(f.h, "slowsrv") })

	warm, warmTook := f.gatewayToolNames(t, f.h)
	if len(warm) != 4 || warmTook > 300*time.Millisecond {
		t.Fatalf("warm: %v in %v", warm, warmTook)
	}
	if fast.lists.Load() != 1 || slow.lists.Load() != 1 {
		t.Fatalf("warm cache refetched: fast=%d slow=%d", fast.lists.Load(), slow.lists.Load())
	}

	// A restarted server serves the persisted lists at once and revalidates.
	waitFor(t, "persisted lists", func() bool { return mcpPersistedCount(t, f.d) == 2 })
	restarted := mcpCacheHandler(f.d, nil)
	after, afterTook := f.gatewayToolNames(t, restarted)
	if len(after) != 4 || afterTook > 300*time.Millisecond {
		t.Fatalf("after restart: %v in %v", after, afterTook)
	}
	t.Logf("gateway tools/list with a 3 s upstream: cold %v (fast server only), warm %v, after restart %v", coldTook.Round(time.Millisecond), warmTook.Round(time.Millisecond), afterTook.Round(time.Millisecond))
	waitFor(t, "background revalidation after restart", func() bool { return slow.lists.Load() == 2 })
}

func mcpCacheHas(h *handler, id string) bool {
	mcpToolsCache.Lock()
	e := mcpToolsCache.m[mcpToolsCacheKey(h, id)]
	mcpToolsCache.Unlock()
	if e == nil {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.tools != nil
}

func mcpPersistedCount(t *testing.T, d *appdeps.Dependencies) int {
	var n int
	_ = d.DB.QueryRow(`SELECT COUNT(*) FROM mcp_tool_list_cache`).Scan(&n)
	return n
}

func TestMCPToolsCacheSingleFlightAndCopies(t *testing.T) {
	up := newMCPToolsUpstream(t, "one", 200*time.Millisecond)
	f := newMCPCacheFixture(t, map[string]*mcpToolsUpstream{"one": up})
	inst, _ := f.h.getMCPInstance(context.Background(), "tenant", "one")
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tools, err := f.h.listMCPToolDefinitions(context.Background(), inst)
			if err == nil && len(tools) == 2 {
				// Callers mutate their copies (qualifiedName, schema normalization).
				tools[0]["qualifiedName"] = "mutated"
				schema, _ := tools[0]["inputSchema"].(map[string]any)
				schema["properties"] = map[string]any{"x": 1}
			}
		}()
	}
	wg.Wait()
	if n := up.lists.Load(); n != 1 {
		t.Fatalf("concurrent cold callers fetched %d times", n)
	}
	tools, _ := f.h.listMCPToolDefinitions(context.Background(), inst)
	schema, _ := tools[0]["inputSchema"].(map[string]any)
	if tools[0]["qualifiedName"] != nil || schema["properties"] != nil {
		t.Fatalf("a caller's mutation leaked into the cache: %#v", tools[0])
	}
}

func TestMCPToolsCacheInvalidationAndStaleFallback(t *testing.T) {
	up := newMCPToolsUpstream(t, "v1", 0)
	f := newMCPCacheFixture(t, map[string]*mcpToolsUpstream{"srv": up})
	ctx := context.Background()
	inst, _ := f.h.getMCPInstance(ctx, "tenant", "srv")
	if tools, err := f.h.listMCPToolDefinitions(ctx, inst); err != nil || tools[0]["name"] != "v1_read" {
		t.Fatalf("first list: %v %v", tools, err)
	}

	// list_changed: served stale once, refreshed in the background.
	up.prefix.Store("v2")
	invalidateMCPTools("srv")
	if tools, _ := f.h.listMCPToolDefinitions(ctx, inst); tools[0]["name"] != "v1_read" {
		t.Fatalf("stale list should be served while revalidating: %v", tools)
	}
	waitFor(t, "revalidated list", func() bool {
		tools, _ := f.h.listMCPToolDefinitions(ctx, inst)
		return len(tools) > 0 && tools[0]["name"] == "v2_read"
	})

	// An upstream error keeps the last good list.
	up.fail.Store(true)
	before := up.lists.Load()
	invalidateMCPTools("srv")
	if tools, err := f.h.listMCPToolDefinitions(ctx, inst); err != nil || tools[0]["name"] != "v2_read" {
		t.Fatalf("stale fallback: %v %v", tools, err)
	}
	waitFor(t, "failed refresh", func() bool { return up.lists.Load() > before })
	time.Sleep(50 * time.Millisecond)
	if tools, err := f.h.listMCPToolDefinitions(ctx, inst); err != nil || tools[0]["name"] != "v2_read" {
		t.Fatalf("after a failed refresh: %v %v", tools, err)
	}

	// A token refresh keeps the list; a reconnect (new secret) or a config
	// change never serves the old one.
	up.fail.Store(false)
	rotated := json.RawMessage(`{"enc":"rotated"}`)
	rekeyMCPToolsSecret(f.h, "srv", inst.Secret, rotated)
	refreshed := inst
	refreshed.Secret = rotated
	if tools, _ := f.h.listMCPToolDefinitions(ctx, refreshed); len(tools) == 0 || tools[0]["name"] != "v2_read" {
		t.Fatalf("token refresh dropped the list: %v", tools)
	}
	up.prefix.Store("v3")
	reconnected := inst
	reconnected.Secret = json.RawMessage(`{"token":"reconnected"}`)
	if tools, _ := f.h.listMCPToolDefinitions(ctx, reconnected); len(tools) == 0 || tools[0]["name"] != "v3_read" {
		t.Fatalf("reconnected instance served its old list: %v", tools)
	}
	other := newMCPToolsUpstream(t, "moved", 0)
	moved := reconnected
	moved.Config, _ = json.Marshal(map[string]any{"url": other.URL})
	if tools, _ := f.h.listMCPToolDefinitions(ctx, moved); len(tools) == 0 || tools[0]["name"] != "moved_read" {
		t.Fatalf("reconfigured instance served its old list: %v", tools)
	}
}

func TestMCPToolsCacheAppliesPolicyPerCaller(t *testing.T) {
	up := newMCPToolsUpstream(t, "pol", 0)
	f := newMCPCacheFixture(t, map[string]*mcpToolsUpstream{"polsrv": up})
	agentA, _ := f.h.store.CreateAgent(context.Background(), "tenant", Agent{Name: "A", SpaceID: f.space})
	now := runtimeTimeString(f.d.Clock())
	if _, err := f.d.DB.Exec(`INSERT INTO mcp_policies(id,tenant_id,agent_id,space_id,name,policy_json,created_at,updated_at) VALUES('p1','tenant',?,?,'deny write','{"toolDenylist":["pol_write"]}',?,?)`, agentA.ID, f.space, now, now); err != nil {
		t.Fatal(err)
	}
	list := func(agent string) []string {
		p := f.p
		p.AgentID = agent
		r := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(httpx.WithPrincipal(context.Background(), p))
		tools, err := f.h.exposedMCPTools(r, p, agent, f.space)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, tool := range tools {
			out = append(out, tool.LocalName)
		}
		return out
	}
	if got := strings.Join(list(agentA.ID), ","); got != "pol_read" {
		t.Fatalf("agent with policy: %s", got)
	}
	if got := strings.Join(list(""), ","); got != "pol_read,pol_write" {
		t.Fatalf("Space caller sees the other caller's filtered list: %s", got)
	}
	if up.lists.Load() != 1 {
		t.Fatalf("lists: %d", up.lists.Load())
	}
}

func TestMCPToolsCacheWarmsRecentlyUsedLists(t *testing.T) {
	up := newMCPToolsUpstream(t, "warm", 0)
	f := newMCPCacheFixture(t, map[string]*mcpToolsUpstream{"warmsrv": up})
	inst, _ := f.h.getMCPInstance(context.Background(), "tenant", "warmsrv")
	if _, err := f.h.listMCPToolDefinitions(context.Background(), inst); err != nil {
		t.Fatal(err)
	}
	lead := mcpToolsWarmLead
	mcpToolsWarmLead = 2 * time.Minute // the 60 s ttl is now "about to expire"
	defer func() { mcpToolsWarmLead = lead }()
	mcpToolsWarmOnce()
	waitFor(t, "warm refresh", func() bool { return up.lists.Load() == 2 })

	// Starting an instance warms it too.
	f.h.warmMCPTools("tenant", "warmsrv")
	waitFor(t, "start warm", func() bool { return up.lists.Load() == 3 })
}

func TestMCPToolsCachePersistenceTableKeysAndCascade(t *testing.T) {
	up := newMCPToolsUpstream(t, "keep", 0)
	f := newMCPCacheFixture(t, map[string]*mcpToolsUpstream{"keepsrv": up})
	inst, _ := f.h.getMCPInstance(context.Background(), "tenant", "keepsrv")
	if _, err := f.h.listMCPToolDefinitions(context.Background(), inst); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "persisted list", func() bool { return mcpPersistedCount(t, f.d) == 1 })
	var key string
	if err := f.d.DB.QueryRow(`SELECT cache_key FROM mcp_tool_list_cache WHERE tenant_id='tenant' AND instance_id='keepsrv'`).Scan(&key); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{string(inst.Secret), string(inst.Config)} {
		plain := sha256.Sum256([]byte(raw))
		if strings.Contains(key, hex.EncodeToString(plain[:16])) {
			t.Fatal("cache key contains a plain hash of the instance's config or secret")
		}
	}
	var store int
	_ = f.d.DB.QueryRow(`SELECT COUNT(*) FROM store_catalog_entries`).Scan(&store)
	if store != 0 {
		t.Fatalf("cache rows leaked into store_catalog_entries: %d", store)
	}
	// Another server secret cannot use (or verify guesses against) the row.
	other := mcpCacheHandler(f.d, nil)
	other.deps = &appdeps.Dependencies{}
	*other.deps = *f.d
	other.deps.Secret = []byte("a different server secret............")
	if _, ok := other.loadPersistedMCPTools(context.Background(), inst, mcpKeyedHash(other, inst.ID, string(inst.Config)), mcpKeyedHash(other, inst.ID, string(inst.Secret))); ok {
		t.Fatal("persisted list accepted under another server secret")
	}
	if _, err := f.d.DB.Exec(`DELETE FROM component_instances WHERE id='keepsrv'`); err != nil {
		t.Fatal(err)
	}
	if n := mcpPersistedCount(t, f.d); n != 0 {
		t.Fatalf("deleted instance left %d cache rows", n)
	}
}

func TestMCPToolsWatchersRevalidateSharedAndUnregister(t *testing.T) {
	up := newMCPToolsUpstream(t, "w1", 0)
	f := newMCPCacheFixture(t, map[string]*mcpToolsUpstream{"watched": up})
	p := httpx.Principal{TenantID: "tenant", APIKey: true, SpaceID: f.space, APIKeyScopes: `["mcp"]`}
	const interval = 100 * time.Millisecond
	type stream struct {
		frames chan time.Time
		done   chan struct{}
		sid    string
	}
	start := func() stream {
		sid := f.h.createSpaceMCPSession(mcpSessionOwner{TenantID: "tenant", SpaceID: f.space}, false)
		s := stream{frames: make(chan time.Time, 16), done: make(chan struct{}), sid: sid}
		pr, pw := io.Pipe()
		go func() {
			defer close(s.done)
			rec := &mcpPipeWriter{header: http.Header{}, w: pw}
			req := httptest.NewRequest(http.MethodGet, "/mcp", nil)
			f.h.watchMCPTools(rec, req, p, f.space, sid, interval)
			pw.Close()
		}()
		go func() {
			buf := make([]byte, 4096)
			for {
				n, err := pr.Read(buf)
				if n > 0 && strings.Contains(string(buf[:n]), "list_changed") {
					s.frames <- time.Now()
				}
				if err != nil {
					return
				}
			}
		}()
		return s
	}
	a, b := start(), start()
	<-a.frames
	<-b.frames
	baseline := up.lists.Load()
	time.Sleep(3 * interval)
	if fetched := up.lists.Load() - baseline; fetched > 4 {
		t.Fatalf("two watchers over 3 intervals fetched %d times; revalidation is not shared", fetched)
	}
	changed := time.Now()
	up.prefix.Store("w2")
	seenA, seenB := <-a.frames, <-b.frames
	latency := max(seenA.Sub(changed), seenB.Sub(changed))
	if latency > 3*interval {
		t.Fatalf("change detected after %v (interval %v)", latency, interval)
	}
	t.Logf("upstream change reached watchers in %v with a %v watcher interval", latency.Round(time.Millisecond), interval)
	f.h.deleteSpaceMCPSession(a.sid)
	f.h.deleteSpaceMCPSession(b.sid)
	<-a.done
	<-b.done
	e := f.h.mcpToolsEntryFor(mcpInstance{ID: "watched", TenantID: "tenant"})
	e.mu.Lock()
	left := len(e.watchers)
	e.mu.Unlock()
	if left != 0 {
		t.Fatalf("ended watchers still registered: %d", left)
	}
}

func TestMCPToolsWatcherNeverBlocksOnSlowUpstream(t *testing.T) {
	slow := newMCPToolsUpstream(t, "slow", 3*time.Second)
	f := newMCPCacheFixture(t, map[string]*mcpToolsUpstream{"slowwatch": slow})
	p := httpx.Principal{TenantID: "tenant", APIKey: true, SpaceID: f.space, APIKeyScopes: `["mcp"]`}
	sid := f.h.createSpaceMCPSession(mcpSessionOwner{TenantID: "tenant", SpaceID: f.space}, false)
	pr, pw := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.h.watchMCPTools(&mcpPipeWriter{header: http.Header{}, w: pw}, httptest.NewRequest(http.MethodGet, "/mcp", nil), p, f.space, sid, 50*time.Millisecond)
		pw.Close()
	}()
	started := time.Now()
	buf := make([]byte, 4096)
	got := ""
	for !strings.Contains(got, "id: ") {
		n, err := pr.Read(buf)
		got += string(buf[:n])
		if err != nil {
			t.Fatal(err)
		}
	}
	if took := time.Since(started); took > mcpToolsColdWait+700*time.Millisecond {
		t.Fatalf("first frame after %v with a 3 s upstream", took)
	}
	f.h.deleteSpaceMCPSession(sid)
	go func() { _, _ = io.Copy(io.Discard, pr) }()
	<-done
}

// mcpPipeWriter is a flushable ResponseWriter that streams into a pipe.
type mcpPipeWriter struct {
	header http.Header
	w      *io.PipeWriter
}

func (m *mcpPipeWriter) Header() http.Header         { return m.header }
func (m *mcpPipeWriter) WriteHeader(int)             {}
func (m *mcpPipeWriter) Write(b []byte) (int, error) { return m.w.Write(b) }
func (m *mcpPipeWriter) Flush()                      {}
