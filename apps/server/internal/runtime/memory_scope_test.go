// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

func botMemorySession(agent Agent, platform, user, project string) Session {
	return Session{ID: platform + "-session", AgentID: agent.ID, Origin: raw(botOrigin{
		BotMode: true, Platform: platform, SpaceID: agent.SpaceID, UserID: user, ProjectID: project,
	})}
}

func TestBotMemoryToolsAndRecallStayInProject(t *testing.T) {
	h, store, agent := seedMemorySearchHarness(t)
	ctx := context.Background()
	main := botMemorySession(agent, "zakurabot", "alice", "p1")
	// Origin ownership takes precedence over any propagated speaker identity.
	alice := withSessionMemoryScope(withMemoryTurnScope(ctx, memoryTurnScope{UserID: "bob"}), main)
	worker := withSessionMemoryScope(ctx, botMemorySession(agent, "bot-work", "alice", "p1"))
	peer := withSessionMemoryScope(ctx, botMemorySession(agent, "agent-peer", "alice", "p1"))
	otherProject := withSessionMemoryScope(ctx, botMemorySession(agent, "zakurabot", "alice", "p2"))
	otherUser := withSessionMemoryScope(ctx, botMemorySession(agent, "zakurabot", "bob", "p1"))
	otherSpace := withSessionMemoryScope(ctx, botMemorySession(Agent{ID: agent.ID, SpaceID: "elsewhere"}, "bot-work", "alice", "p1"))
	defaultProject := withSessionMemoryScope(ctx, botMemorySession(agent, "zakurabot", "alice", ""))

	const sharedText = "delivery windows on Monday morning at seven"
	legacy, err := store.CreateMemory(ctx, "tenant", agent.ID, Memory{Content: sharedText, Layer: "fact", Pinned: true})
	if err != nil {
		t.Fatal(err)
	}
	remember := func(c context.Context, content string) string {
		t.Helper()
		out, err := h.runBuiltinTool(c, "tenant", agent.ID, "memory_remember", raw(map[string]any{
			"content": content, "layer": "fact", "pinned": true, "userId": "bob", "scope": "global",
		}))
		return decodeBuiltinResult(t, out, err)["id"].(string)
	}
	id := remember(alice, sharedText)
	if id == legacy.ID || remember(worker, sharedText+" sharp") != id || remember(peer, sharedText+" sharp") != id {
		t.Fatal("scoped consolidation must be shared only among sessions of the same project, user and agent")
	}
	otherID := remember(otherProject, sharedText)
	if otherID == id || otherID == legacy.ID {
		t.Fatal("duplicate content matched a different namespace")
	}
	for _, tc := range []struct {
		c    context.Context
		want string
	}{{ctx, legacy.ID}, {worker, id}, {peer, id}, {otherProject, otherID}, {otherUser, ""}, {defaultProject, ""}, {otherSpace, ""}} {
		out, err := h.runBuiltinTool(tc.c, "tenant", agent.ID, "memory_search", raw(map[string]any{"query": "delivery", "scope": "all"}))
		results := decodeBuiltinResult(t, out, err)["results"].([]any)
		prompt := h.promptMemories(tc.c, "tenant", agent.ID, "delivery")
		if tc.want == "" {
			if len(results) != 0 || len(prompt) != 0 {
				t.Fatalf("foreign memory: tool=%v prompt=%v", results, prompt)
			}
		} else if len(results) != 1 || results[0].(map[string]any)["id"] != tc.want || len(prompt) != 1 || prompt[0].ID != tc.want {
			t.Fatalf("want %s: tool=%v prompt=%v", tc.want, results, prompt)
		}
	}
	for _, args := range []map[string]any{{"scope": "global"}, {"scope": "group", "group_id": "p2"}} {
		out, err := h.runMemorySearch(alice, "tenant", agent.ID, args)
		if len(decodeBuiltinResult(t, out, err)["results"].([]any)) != 0 {
			t.Fatalf("scope argument escaped project: %s", out)
		}
	}
	items, err := store.ListMemories(alice, "tenant", agent.ID, "", "", 10)
	if err != nil || len(items) != 1 || items[0].UserID == nil || *items[0].UserID != "alice" || items[0].RecallCount != 2 || items[0].Content != sharedText+" sharp" {
		t.Fatalf("ownership, consolidation or reinforcement: %+v %v", items, err)
	}
	for _, sess := range []Session{
		botMemorySession(agent, "agent-peer", "", "p1"),
		botMemorySession(Agent{ID: agent.ID}, "bot-work", "alice", "p1"),
		botMemorySession(Agent{ID: "different", SpaceID: agent.SpaceID}, "bot-work", "alice", "p1"),
		{AgentID: agent.ID, Origin: raw(map[string]any{"botMode": true, "userId": 1})},
	} {
		bad := withSessionMemoryScope(ctx, sess)
		if _, err := h.runMemoryRemember(bad, "tenant", agent.ID, map[string]any{"content": "invalid"}); err == nil {
			t.Fatal("invalid scope allowed write")
		}
		if hits := h.promptMemories(bad, "tenant", agent.ID, "delivery"); len(hits) != 0 {
			t.Fatalf("invalid scope fell back to legacy memory: %v", hits)
		}
	}
	if hits := h.promptMemories(alice, "different-tenant", agent.ID, "delivery"); len(hits) != 0 {
		t.Fatalf("foreign tenant: %v", hits)
	}
}

func TestBotMemoryDispatchRebuildsScopeAndChecksActor(t *testing.T) {
	h, store, agent := seedMemorySearchHarness(t)
	seedBotUser(t, store)
	ctx := context.Background()
	worker, err := store.CreateSession(ctx, "tenant", "user", agent.ID, botMemorySession(agent, "bot-work", "user", ""))
	if err != nil {
		t.Fatal(err)
	}
	actor := httpx.Principal{TenantID: "tenant", UserID: "user"}
	owner := httpx.WithPrincipal(ctx, actor)
	if _, _, err := h.zakuraBotRoster(owner, actor); err != nil {
		t.Fatal(err)
	}
	args := raw(map[string]any{"content": "worker memory"})
	if _, err := h.dispatchAgentTool(owner, "tenant", agent.ID, worker.ID, "call", "memory_remember", args); err != nil {
		t.Fatal(err)
	}
	if items, err := store.ListMemories(ctx, "tenant", agent.ID, "", "", 10); err != nil || len(items) != 0 {
		t.Fatalf("worker tool wrote unscoped memory: %v %v", items, err)
	}
	if items, err := store.ListMemories(withSessionMemoryScope(ctx, worker), "tenant", agent.ID, "", "", 10); err != nil || len(items) != 1 {
		t.Fatalf("missing scoped worker memory: %v %v", items, err)
	}
	foreign := httpx.WithPrincipal(ctx, httpx.Principal{TenantID: "tenant", UserID: "other"})
	for _, c := range []context.Context{ctx, foreign} {
		for _, name := range []string{"memory_search", "memory_remember"} {
			if _, err := h.dispatchAgentTool(c, "tenant", agent.ID, worker.ID, "replay", name, args); err == nil {
				t.Fatalf("unauthorized %s replay allowed", name)
			}
		}
	}
}

func TestBotMemoryManagementGraphAndEmbeddingIsolation(t *testing.T) {
	h, store, agent := seedMemorySearchHarness(t)
	ctx := context.Background()
	main := botMemorySession(agent, "zakurabot", "alice", "")
	private := withSessionMemoryScope(ctx, main)
	secret, err := store.CreateMemory(private, "tenant", agent.ID, Memory{Content: "orchard", Layer: "core"})
	if err != nil {
		t.Fatal(err)
	}
	global, err := store.CreateMemory(ctx, "tenant", agent.ID, Memory{Content: "garden"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateMemory(ctx, "tenant", agent.ID, secret); !errors.Is(err, ErrNotFound) {
		t.Fatalf("legacy API accepted forged scope: %v", err)
	}
	if _, err := h.deps.DB.Exec(`INSERT INTO memory_edges(id, tenant_id, agent_id, from_memory_id, to_memory_id, relation, weight, created_at) VALUES('edge','tenant',?,?,?,'related','1',?)`, agent.ID, secret.ID, global.ID, h.deps.Clock()); err != nil {
		t.Fatal(err)
	}
	if hits := h.promptMemories(private, "tenant", agent.ID, "orchard"); len(hits) != 1 || hits[0].ID != secret.ID {
		t.Fatalf("graph expansion crossed scope: %v", hits)
	}
	if err := h.setMemoryEmbedding(private, "tenant", agent.ID, secret.ID, secret.Content, []float64{1, 0}, "test"); err != nil {
		t.Fatal(err)
	}
	if hits := h.memoryEmbeddingHits(private, "tenant", agent.ID, []float64{1, 0}, 1); len(hits) != 1 || hits[0].Memory.ID != secret.ID {
		t.Fatalf("missing scoped vector: %v", hits)
	}
	if hits := h.memoryEmbeddingHits(ctx, "tenant", agent.ID, []float64{1, 0}, 1); len(hits) != 0 {
		t.Fatalf("foreign vector: %v", hits)
	}
	if err := h.setMemoryEmbedding(ctx, "tenant", agent.ID, secret.ID, "other", []float64{0, 1}, "test"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unscoped vector update: %v", err)
	}
	router := chi.NewRouter()
	RegisterRoutes(router, h.deps)
	server := httptest.NewServer(router)
	defer server.Close()
	base := server.URL + "/api/agents/" + agent.ID + "/memory"
	code, graph := doJSON(t, server.Client(), http.MethodGet, base+"/graph", "zk_tenant", nil)
	if code != http.StatusOK || len(graph["nodes"].([]any)) != 1 || len(graph["edges"].([]any)) != 0 {
		t.Fatalf("graph: %d %v", code, graph)
	}
	code, overview := doJSON(t, server.Client(), http.MethodGet, base, "zk_tenant", nil)
	if code != http.StatusOK || gwMap(overview["stats"])["total"] != float64(1) || gwMap(gwMap(overview["embedding"])["stats"])["withEmbedding"] != float64(0) {
		t.Fatalf("overview: %d %v", code, overview)
	}
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPatch, "/items/" + secret.ID, map[string]any{"content": "changed"}},
		{http.MethodDelete, "/items/" + secret.ID, nil},
		{http.MethodPost, "/edges", map[string]any{"fromMemoryId": global.ID, "toMemoryId": secret.ID}},
		{http.MethodDelete, "/edges/edge", nil},
	} {
		if code, body := doJSON(t, server.Client(), tc.method, base+tc.path, "zk_tenant", tc.body); code != http.StatusNotFound {
			t.Fatalf("%s %s: %d %v", tc.method, tc.path, code, body)
		}
	}
	if count, err := store.ClearMemories(ctx, "tenant", agent.ID); err != nil || count != 1 {
		t.Fatalf("clear: %d %v", count, err)
	}
	items, err := store.ListMemories(private, "tenant", agent.ID, "", "", 10)
	if err != nil || len(items) != 1 || items[0].Content != secret.Content {
		t.Fatalf("private memory modified: %v %v", items, err)
	}
}

func TestBotMemoryPostRunIsScopedWithoutProfileBridge(t *testing.T) {
	service, agent, _ := loopHarness(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, textCompletion(`[{"content":"User likes tea","layer":"preference"}]`))
	})
	agent.EnableMemory = true
	service.memoryWriter = service.store.CreateMemory
	ctx := context.Background()
	h := &handler{store: service.store, deps: service.store.deps}
	service.store.touchBotUserProfile(ctx, "tenant", agent.ID, "alice", "Alice", "dm", "", "legacy profile")
	for _, project := range []string{"", "project"} {
		sess := botMemorySession(agent, "agent-peer", "alice", project)
		req := TurnRequest{Tenant: "tenant", Agent: agent.ID, Session: sess.ID, UserID: "alice", Content: "Tea please"}
		for range 2 {
			service.afterTurn(req, agent, sess, cloudConfig{AutoMemory: true}, "m", "OK")
		}
		c := withSessionMemoryScope(ctx, sess)
		items, err := service.store.ListMemories(c, "tenant", agent.ID, "", "", 10)
		if err != nil || len(items) != 1 || items[0].Source != "auto" || items[0].UserID == nil || *items[0].UserID != "alice" {
			t.Fatalf("project %q auto memories: %v %v", project, items, err)
		}
		if got := h.buildCrossChatDigest(c, "tenant", agent.ID, sess, "alice"); got != "" {
			t.Fatalf("profile bridge: %s", got)
		}
	}
	var summary string
	if err := h.deps.DB.QueryRow(`SELECT profile_summary FROM bot_user_profiles WHERE agent_id=? AND user_id='alice'`, agent.ID).Scan(&summary); err != nil || summary != "- legacy profile" {
		t.Fatalf("legacy profile changed: %s %v", summary, err)
	}
}
