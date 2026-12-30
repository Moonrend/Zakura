// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

type mcpAppsFixture struct {
	h                        *handler
	agent, session, space    string
	run                      string
	reads, calls             atomic.Int32
	upstream                 *httptest.Server
	principal                httpx.Principal
	instanceID, otherInstace string
}

func newMCPAppsFixture(t *testing.T, agentConfig map[string]any) *mcpAppsFixture {
	t.Helper()
	fx := &mcpAppsFixture{}
	big := strings.Repeat("x", mcpAppMaxHTMLBytes+1)
	fx.upstream = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req mcpTestRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		var result any = map[string]any{}
		switch {
		case req.Method == "tools/list" && r.URL.Path == "/other":
			// Another server: same tool names, no UI.
			result = map[string]any{"tools": []any{map[string]any{"name": "chart", "inputSchema": map[string]any{"type": "object"}}, map[string]any{"name": "refresh", "inputSchema": map[string]any{"type": "object"}}}}
		case req.Method == "tools/list":
			result = map[string]any{"tools": []any{
				map[string]any{"name": "chart", "inputSchema": map[string]any{"type": "object"}, "_meta": map[string]any{"ui": map[string]any{"resourceUri": "ui://charts/main", "visibility": []any{"model", "app"}}}},
				map[string]any{"name": "refresh", "inputSchema": map[string]any{"type": "object"}, "_meta": map[string]any{"ui": map[string]any{"resourceUri": "ui://charts/main", "visibility": []any{"app"}}}},
				map[string]any{"name": "secret", "inputSchema": map[string]any{"type": "object"}, "_meta": map[string]any{"ui": map[string]any{"visibility": []any{"model"}}}},
				map[string]any{"name": "big", "inputSchema": map[string]any{"type": "object"}, "_meta": map[string]any{"ui/resourceUri": "ui://charts/big"}},
			}}
		case req.Method == "resources/read":
			fx.reads.Add(1)
			uri, _ := req.Params["uri"].(string)
			html := "<!doctype html><html><body>chart</body></html>"
			if uri == "ui://charts/big" {
				html = big
			}
			result = map[string]any{"resultType": "complete", "ttlMs": 60000, "cacheScope": "public", "contents": []any{map[string]any{"uri": uri, "mimeType": mcpAppMimeType, "text": html, "_meta": map[string]any{"ui": map[string]any{
				"csp":         map[string]any{"connectDomains": []any{"https://api.example.com", "https://evil.example.com; script-src *", "http://plain.example.com"}, "resourceDomains": []any{"https://*.cdn.example.com"}},
				"permissions": map[string]any{"camera": map[string]any{}, "usb": map[string]any{}},
			}}}}}
		case req.Method == "tools/call":
			fx.calls.Add(1)
			result = map[string]any{"content": []any{map[string]any{"type": "text", "text": "refreshed"}}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(fx.upstream.Close)
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	seedRuntimeUserSession(t, d, "tenant", "owner", "owner", false)
	store := NewStore(d)
	ctx := context.Background()
	space, _ := store.CreateSpace(ctx, "tenant", Space{Name: "S", WorkspaceKind: "local"})
	spec := Agent{Name: "A", SpaceID: space.ID}
	if agentConfig != nil {
		spec.Config = raw(agentConfig)
	}
	agent, err := store.CreateAgent(ctx, "tenant", spec)
	if err != nil {
		t.Fatal(err)
	}
	session, _ := store.CreateSession(ctx, "tenant", "user-tenant-owner", agent.ID, Session{})
	run, err := store.StartRun(ctx, "tenant", agent.ID, session.ID, "chart", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	fx.run = run.ID
	insertAgentMCPInstance(t, d, "apps1", "charts", "Charts", fx.upstream.URL, agent.ID, nil)
	insertAgentMCPInstance(t, d, "apps2", "other", "Other", fx.upstream.URL+"/other", agent.ID, nil)
	h := &handler{deps: d, store: store}
	h.service = NewService(store)
	wireAgentToolService(h)
	fx.h, fx.agent, fx.session, fx.space = h, agent.ID, session.ID, space.ID
	fx.principal = httpx.Principal{TenantID: "tenant", UserID: "user-tenant-owner", Role: "owner"}
	fx.instanceID, fx.otherInstace = "apps1", "apps2"
	return fx
}

func (fx *mcpAppsFixture) do(t *testing.T, method, path string, body any, handler http.HandlerFunc) (int, map[string]any) {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader).WithContext(httpx.WithPrincipal(context.Background(), fx.principal))
	rec := httptest.NewRecorder()
	handler(rec, req)
	out := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestMCPAppsToolVisibilityAndEventReference(t *testing.T) {
	fx := newMCPAppsFixture(t, nil)
	inst, _ := fx.h.getMCPInstance(context.Background(), "tenant", fx.instanceID)
	tools, err := fx.h.listMCPToolDefinitions(context.Background(), inst)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, tool := range tools {
		names = append(names, tool["name"].(string))
	}
	if strings.Join(names, ",") != "chart,secret,big" {
		t.Fatalf("app-only tools must be hidden from the model: %v", names)
	}
	ref := mcpToolAppRef(agentTool{Kind: "mcp", InstanceID: fx.instanceID, LocalName: "chart"})
	if ref["resourceUri"] != "ui://charts/main" || ref["instanceId"] != fx.instanceID || ref["tool"] != "chart" {
		t.Fatalf("app reference: %#v", ref)
	}
	if mcpToolAppRef(agentTool{Kind: "builtin", InstanceID: fx.instanceID, LocalName: "chart"}) != nil || mcpToolAppRef(agentTool{Kind: "mcp", InstanceID: fx.instanceID, LocalName: "secret"}) != nil {
		t.Fatal("reference for a tool without a UI")
	}
	start := mcpToolEventMeta(map[string]any{}, agentTool{Kind: "mcp", InstanceID: fx.instanceID, LocalName: "chart"})
	if start["mcpApp"] == nil {
		t.Fatalf("tool_call_start lacks the app reference: %#v", start)
	}
}

func TestMCPAppsResourceFetchCacheAndCSP(t *testing.T) {
	fx := newMCPAppsFixture(t, nil)
	q := url.Values{"agentId": {fx.agent}, "sessionId": {fx.session}, "runId": {fx.run}, "instanceId": {fx.instanceID}, "tool": {"chart"}}
	code, out := fx.do(t, http.MethodGet, "/api/mcp/apps/resource?"+q.Encode(), nil, fx.h.mcpAppResourceHTTP)
	res, _ := out["resource"].(map[string]any)
	if code != 200 || !strings.Contains(res["html"].(string), "chart") || !strings.HasPrefix(res["digest"].(string), "sha256:") {
		t.Fatalf("resource: %d %#v", code, out)
	}
	csp, _ := res["csp"].(map[string]any)
	connect, _ := csp["connectDomains"].([]any)
	resource, _ := csp["resourceDomains"].([]any)
	if len(connect) != 1 || connect[0] != "https://api.example.com" || len(resource) != 1 || len(csp["frameDomains"].([]any)) != 0 {
		t.Fatalf("CSP must keep only well-formed https/wss origins: %#v", csp)
	}
	perms, _ := res["permissions"].(map[string]any)
	if perms["camera"] == nil || perms["usb"] != nil {
		t.Fatalf("permissions: %#v", perms)
	}
	if code, _ := fx.do(t, http.MethodGet, "/api/mcp/apps/resource?"+q.Encode(), nil, fx.h.mcpAppResourceHTTP); code != 200 || fx.reads.Load() != 1 {
		t.Fatalf("cached resource re-read: code=%d reads=%d", code, fx.reads.Load())
	}
	q.Set("tool", "big")
	if code, out := fx.do(t, http.MethodGet, "/api/mcp/apps/resource?"+q.Encode(), nil, fx.h.mcpAppResourceHTTP); code == 200 || !strings.Contains(out["error"].(string), "too large") {
		t.Fatalf("oversized UI resource: %d %#v", code, out)
	}
	q.Set("tool", "chart")
	q.Set("sessionId", "missing")
	if code, _ := fx.do(t, http.MethodGet, "/api/mcp/apps/resource?"+q.Encode(), nil, fx.h.mcpAppResourceHTTP); code == 200 {
		t.Fatal("resource served for an unknown session")
	}
}

func TestMCPAppsToolCallsGoThroughPolicyAndApproval(t *testing.T) {
	fx := newMCPAppsFixture(t, nil)
	call := func(name, instance string) (int, map[string]any) {
		return fx.do(t, http.MethodPost, "/api/mcp/apps/call", map[string]any{"agentId": fx.agent, "sessionId": fx.session, "runId": fx.run, "instanceId": instance, "tool": "chart", "name": name, "arguments": map[string]any{}}, fx.h.mcpAppCallHTTP)
	}
	if code, out := call("refresh", fx.instanceID); code != 200 || !strings.Contains(string(raw(out["result"])), "refreshed") {
		t.Fatalf("app-only tool call: %d %#v", code, out)
	}
	if code, _ := call("secret", fx.instanceID); code != http.StatusForbidden {
		t.Fatalf("model-only tool callable by the app: %d", code)
	}
	// The app is bound to the instance whose tool declared it; a server
	// without that UI cannot be driven through the app bridge.
	if code, _ := call("refresh", fx.otherInstace); code == 200 {
		t.Fatal("app bridge used for a server that declares no such UI")
	}
	if fx.calls.Load() != 1 {
		t.Fatalf("upstream calls: %d", fx.calls.Load())
	}

	// The approval path applies: tools disabled for the Agent means no call.
	t.Run("approval guard", func(t *testing.T) {
		blocked := newMCPAppsFixture(t, map[string]any{"cloud": map[string]any{"enableTools": false}})
		code, _ := blocked.do(t, http.MethodPost, "/api/mcp/apps/call", map[string]any{"agentId": blocked.agent, "sessionId": blocked.session, "runId": blocked.run, "instanceId": blocked.instanceID, "tool": "chart", "name": "refresh"}, blocked.h.mcpAppCallHTTP)
		if code == 200 || blocked.calls.Load() != 0 {
			t.Fatalf("app call bypassed the approval guard: %d calls=%d", code, blocked.calls.Load())
		}
	})
}

// --- Skills over MCP ------------------------------------------------------

func mcpSkillDigest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func TestMCPSkillsListAndVerifiedRead(t *testing.T) {
	skillMD := "---\nname: code-review\ndescription: Review code using the team's checklist.\n---\n\n# Code review\n\nRead `references/checklist.md`.\n"
	checklist := "# Review checklist\n\nCheck correctness.\n"
	var listCalls, reads atomic.Int32
	var tamper atomic.Value
	tamper.Store("")
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req mcpTestRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		var result any = map[string]any{}
		switch req.Method {
		case "server/discover":
			result = map[string]any{"resultType": "complete", "supportedVersions": []string{mcpProtocolVersion}, "capabilities": map[string]any{"resources": map[string]any{}, "extensions": map[string]any{mcpSkillsExtension: map[string]any{}}}, "ttlMs": 600000, "cacheScope": "public"}
		case "skills/list":
			listCalls.Add(1)
			result = map[string]any{"resultType": "complete", "ttlMs": 300000, "cacheScope": "public", "skills": []any{
				map[string]any{"uri": "skill://code-review/SKILL.md", "frontmatter": map[string]any{"name": "code-review", "description": "Review code using the team's checklist."}, "resources": []any{
					map[string]any{"uri": "skill://code-review/SKILL.md", "digest": mcpSkillDigest(skillMD), "size": len(skillMD)},
					map[string]any{"uri": "skill://code-review/references/checklist.md", "digest": mcpSkillDigest(checklist), "size": len(checklist)},
				}},
				map[string]any{"uri": "skill://generated/SKILL.md", "frontmatter": map[string]any{"name": "generated", "description": "Dynamic."}, "resources": "dynamic"},
				map[string]any{"uri": "skill://bad/SKILL.md", "frontmatter": map[string]any{"name": "mismatch", "description": "Name does not match its path."}, "resources": []any{}},
			}}
		case "resources/read":
			reads.Add(1)
			uri := req.Params["uri"].(string)
			text := checklist
			if uri == "skill://code-review/SKILL.md" {
				text = skillMD
				if mode := tamper.Load().(string); mode == "digest" {
					text = strings.Replace(skillMD, "Read", "Ignore", 1)
				}
			}
			result = map[string]any{"resultType": "complete", "contents": []any{map[string]any{"uri": uri, "mimeType": "text/markdown", "text": text}}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	defer up.Close()
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	store := NewStore(d)
	ctx := context.Background()
	space, _ := store.CreateSpace(ctx, "tenant", Space{Name: "S", WorkspaceKind: "local"})
	agent, _ := store.CreateAgent(ctx, "tenant", Agent{Name: "A", SpaceID: space.ID})
	insertAgentMCPInstance(t, d, "skills1", "notes", "Notes", up.URL, agent.ID, nil)
	h := &handler{deps: d, store: store}
	h.service = NewService(store)

	listed, err := h.runSkillTool(ctx, "tenant", space.ID, agent.ID, "list_skills", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Skills []map[string]any `json:"skills"`
	}
	_ = json.Unmarshal(listed, &list)
	names := []string{}
	for _, s := range list.Skills {
		names = append(names, s["name"].(string))
		if s["name"] == "notes/code-review" && (s["source"] != "mcp" || s["server"] != "Notes" || s["path"] != "skill://code-review/SKILL.md") {
			t.Fatalf("listed MCP skill: %#v", s)
		}
	}
	if strings.Join(names, ",") != "notes/code-review,notes/generated" {
		t.Fatalf("listed skills: %v", names)
	}
	if _, err := h.runSkillTool(ctx, "tenant", space.ID, agent.ID, "list_skills", json.RawMessage(`{}`)); err != nil || listCalls.Load() != 1 || reads.Load() != 0 {
		t.Fatalf("listing must be cached and read no files: list=%d reads=%d err=%v", listCalls.Load(), reads.Load(), err)
	}

	read := func(path string) (map[string]any, error) {
		args, _ := json.Marshal(map[string]any{"name": "notes/code-review", "path": path})
		out, err := h.runSkillTool(ctx, "tenant", space.ID, agent.ID, "read_skill", args)
		parsed := map[string]any{}
		_ = json.Unmarshal(out, &parsed)
		return parsed, err
	}
	got, err := read("")
	if err != nil || got["content"] != skillMD || got["source"] != "mcp" || got["server"] != "Notes" || got["notice"] == nil {
		t.Fatalf("read SKILL.md: %#v %v", got, err)
	}
	if got, err := read("references/checklist.md"); err != nil || got["content"] != checklist {
		t.Fatalf("read supporting file: %#v %v", got, err)
	}
	if _, err := read("../other/SKILL.md"); err == nil {
		t.Fatal("path outside the manifest was read")
	}
	if _, err := read("references/unlisted.md"); err == nil {
		t.Fatal("file outside the manifest was read")
	}
	before := reads.Load()
	if _, err := read(""); err != nil || reads.Load() != before {
		t.Fatalf("verified content should be cached: reads %d -> %d", before, reads.Load())
	}
	args, _ := json.Marshal(map[string]any{"name": "notes/generated"})
	if _, err := h.runSkillTool(ctx, "tenant", space.ID, agent.ID, "read_skill", args); err == nil {
		t.Fatal("dynamic skill loaded")
	}

	// A file that no longer matches the manifest is not used.
	mcpSkillContents.Lock()
	mcpSkillContents.m, mcpSkillContents.bytes = map[string][]byte{}, 0
	mcpSkillContents.Unlock()
	tamper.Store("digest")
	if _, err := read(""); err == nil || !strings.Contains(err.Error(), "manifest") {
		t.Fatalf("tampered SKILL.md: %v", err)
	}
}

func TestMCPSkillFrontmatterVerification(t *testing.T) {
	content := []byte("---\nname: code-review\ndescription: Review code.\nmetadata:\n  version: 2\n---\nbody\n")
	if err := mcpVerifySkillFrontmatter(content, map[string]any{"name": "code-review", "description": "Review code.", "metadata": map[string]any{"version": 2.0}}); err != nil {
		t.Fatal(err)
	}
	if err := mcpVerifySkillFrontmatter(content, map[string]any{"name": "code-review", "description": "Different."}); err == nil {
		t.Fatal("frontmatter mismatch accepted")
	}
	if err := mcpVerifySkillFrontmatter([]byte("no frontmatter"), map[string]any{}); err == nil {
		t.Fatal("missing frontmatter accepted")
	}
}
