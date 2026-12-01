// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

func TestCodexSubscriptionImageMCP(t *testing.T) {
	rig := newDeviceTestRig(t)
	h := rig.h
	ctx := context.Background()
	h.service = NewService(h.store)
	u, err := h.store.CreateUpstream(ctx, "tenant", Upstream{Name: "Subscription", Protocol: "codex", Status: "auth_required"})
	if err != nil {
		t.Fatal(err)
	}
	h.service.gateway.providerClient = &http.Client{Transport: deviceRoundTripper(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer access-secret" || r.Header.Get("ChatGPT-Account-ID") != "account-1" {
			return nil, fmt.Errorf("missing subscription credentials")
		}
		switch r.URL.Path {
		case "/backend-api/codex/models":
			return deviceResponse(200, `{"models":[{"slug":"text-only"},{"slug":"image-capable","experimental_supported_tools":["image_generation"]}]}`), nil
		case "/backend-api/codex/responses":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["model"] != "image-capable" || gwStr(gwMap(body["tool_choice"])["type"]) != "image_generation" {
				return nil, fmt.Errorf("unexpected image request")
			}
			return deviceResponse(200, "data: {\"type\":\"response.output_item.done\",\"item\":{\"type\":\"image_generation_call\",\"result\":\"aW1hZ2U=\"}}\n\n"), nil
		default:
			return nil, fmt.Errorf("unexpected path %s", r.URL.Path)
		}
	})}
	auth := func(serve http.HandlerFunc, body string) map[string]any {
		t.Helper()
		route := chi.NewRouteContext()
		route.URLParams.Add("id", u.ID)
		r := httptest.NewRequest("POST", "/", strings.NewReader(body))
		r = r.WithContext(contextWithRoutePrincipal(ctx, route, httpx.Principal{TenantID: "tenant", Role: "owner"}))
		w := httptest.NewRecorder()
		serve(w, r)
		var out map[string]any
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || strings.Contains(w.Body.String(), "secret") {
			t.Fatalf("auth status=%d %s", w.Code, w.Body.String())
		}
		return out
	}
	start := auth(h.modelAuthStart, "{}")
	poll := string(rawJSON(map[string]any{"loginId": start["loginId"]}))
	if snap := auth(h.modelAuthPoll, poll); snap["userCode"] != start["userCode"] || rig.polls.Load() != 0 {
		t.Fatal(snap)
	}
	rig.advance(6 * time.Second)
	if snap := auth(h.modelAuthPoll, poll); snap["status"] != "complete" || snap["modelSyncFailed"] != nil {
		t.Fatal(snap)
	}
	p := httpx.Principal{TenantID: "tenant", SpaceID: rig.space.ID}
	r := httptest.NewRequest("POST", "/mcp", nil)
	tools, err := h.exposedMCPTools(r, p, "", rig.space.ID)
	if err != nil || len(tools) != 1 || tools[0].LocalName != "generate_image" {
		t.Fatalf("tools=%+v err=%v", tools, err)
	}
	name := tools[0].Name
	raw, err := h.callExposedMCPTool(r, p, rig.space.ID, tools, name, json.RawMessage(`{"prompt":"draw a tree"}`))
	if err != nil || !strings.Contains(string(raw), `"type":"image"`) {
		t.Fatal(string(raw), err)
	}
	if err = h.markMissingImageModels(ctx, "tenant", u.ID, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = h.callExposedMCPTool(r, p, rig.space.ID, tools, name, json.RawMessage(`{"prompt":"draw"}`)); err == nil {
		t.Fatal("removed capability still callable")
	}
	if _, err = h.discoverUpstreamModels(ctx, "tenant", u.ID); err != nil {
		t.Fatal(err)
	}
	auth(h.modelAuthLogout, "{}")
	if _, err = h.callExposedMCPTool(r, p, rig.space.ID, tools, name, json.RawMessage(`{"prompt":"draw"}`)); err == nil {
		t.Fatal("logged-out route still callable")
	}
}

func TestOpenAIImageRouteInAgentWorkspace(t *testing.T) {
	root := t.TempDir()
	t.Setenv("ZAKURA_WORKSPACE_ROOT", root)
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	h := &handler{deps: d, store: NewStore(d)}
	h.service = NewService(h.store)
	ctx := context.Background()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			io.WriteString(w, `{"data":[{"id":"gpt-image-1"}]}`)
		case "/v1/images/generations":
			io.WriteString(w, `{"data":[{"b64_json":"aW1hZ2U="}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	u, err := h.store.CreateUpstream(ctx, "tenant", Upstream{Name: "OpenAI", Protocol: "openai", Config: rawJSON(map[string]string{"baseUrl": server.URL})})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.discoverUpstreamModels(ctx, "tenant", u.ID); err != nil {
		t.Fatal(err)
	}
	space, err := h.store.CreateSpace(ctx, "tenant", Space{Name: "Images", WorkspaceKind: "local"})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := h.store.CreateAgent(ctx, "tenant", Agent{SpaceID: space.ID, Name: "Artist"})
	if err != nil {
		t.Fatal(err)
	}
	tools := h.agentMCPCatalogTools(ctx, "tenant", agent.ID, space.ID)
	if len(tools) != 1 {
		t.Fatal(tools)
	}
	out, err := h.runCatalogMCPTool(ctx, "tenant", agent.ID, tools[0].Name, json.RawMessage(`{"prompt":"a tree"}`))
	if err != nil {
		t.Fatal(err)
	}
	var saved struct{ Path string }
	if json.Unmarshal(out, &saved) != nil || !strings.HasPrefix(saved.Path, "/generated/") {
		t.Fatal(string(out))
	}
	file, err := os.ReadFile(filepath.Join(root, "tenant", space.ID, saved.Path))
	if err != nil || string(file) != "image" {
		t.Fatal("generated file", err)
	}
}

func TestConcurrentSubscriptionRefresh(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	g := NewGateway(NewStore(d))
	ctx := context.Background()
	u, err := g.store.CreateUpstream(ctx, "tenant", Upstream{Name: "subscription", Protocol: "codex", Config: rawJSON(map[string]any{"baseUrl": "https://chatgpt.com", "accessToken": "old", "refreshToken": "refresh", "tokenExpiresAt": time.Now().Unix()})})
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	d.HTTPClient = &http.Client{Transport: deviceRoundTripper(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.URL.Host != "auth.openai.com" || r.FormValue("refresh_token") != "refresh" {
			return nil, fmt.Errorf("unexpected refresh request")
		}
		return deviceResponse(200, `{"access_token":"new","refresh_token":"rotated","expires_in":3600}`), nil
	})}
	var group sync.WaitGroup
	for range 16 {
		group.Go(func() {
			cfg, err := g.upstreamCredentials(ctx, "tenant", u)
			if err != nil || cfg.APIKey != "new" || cfg.RefreshToken != "rotated" {
				t.Error("refresh result", err)
			}
		})
	}
	group.Wait()
	if calls.Load() != 1 {
		t.Fatalf("%d token exchanges", calls.Load())
	}
}

func TestAgentConcurrentSessionsThroughGateway(t *testing.T) {
	const count = 64
	entered := make(chan struct{}, count)
	release := make(chan struct{})
	var once sync.Once
	finish := func() { once.Do(func() { close(release) }) }
	defer finish()
	service, agent, _ := loopHarness(t, func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, textCompletion("ok"))
	})
	ctx := context.Background()
	runs := map[string]string{}
	for range count {
		session, err := service.store.CreateSession(ctx, "tenant", "", agent.ID, Session{})
		if err != nil {
			t.Fatal(err)
		}
		run, _, err := service.StartTurn(ctx, "tenant", agent.ID, session.ID, "hello", nil, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		runs[session.ID] = run.ID
	}
	deadline := time.After(15 * time.Second)
	for i := range count {
		select {
		case <-entered:
		case <-deadline:
			t.Fatalf("only %d of %d sessions reached provider", i, count)
		}
	}
	finish()
	for sid, rid := range runs {
		waitForAgentRun(t, service.store, agent.ID, sid, rid)
	}
}
