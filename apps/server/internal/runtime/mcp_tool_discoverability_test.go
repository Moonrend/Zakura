// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

func mcpListVia(t *testing.T, h *handler, ctx context.Context, body map[string]any) map[string]any {
	t.Helper()
	raw, _ := json.Marshal(body)
	method, _ := body["method"].(string)
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(raw)).WithContext(ctx)
	for k, v := range mcpModernHeaders(method, "") {
		req.Header[k] = v
	}
	if params, _ := body["params"].(map[string]any); params != nil {
		if name, ok := mcpRequestName(method, params); ok {
			req.Header.Set("Mcp-Name", mcpEncodeHeaderValue(name))
		}
	}
	rec := httptest.NewRecorder()
	h.mcpServer(rec, req)
	out := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out
}

func mcpListedNames(out map[string]any) (map[string]map[string]any, string) {
	result, _ := out["result"].(map[string]any)
	tools, _ := result["tools"].([]any)
	names := map[string]map[string]any{}
	search := ""
	for _, raw := range tools {
		tool := raw.(map[string]any)
		names[tool["name"].(string)] = tool
		if tool["name"] == "tool_search" {
			search, _ = tool["description"].(string)
		}
	}
	return names, search
}

func TestMCPCoreToolsAreListedDirectlyForACPAndSpaceClients(t *testing.T) {
	x := newACPCallerHarness(t)
	space := httpx.Principal{TenantID: "tenant", APIKey: true, SpaceID: x.space, APIKeyScopes: `["mcp"]`}
	for name, ctx := range map[string]context.Context{
		"ACP caller":   x.ctx,
		"Space client": httpx.WithPrincipal(context.Background(), space),
	} {
		t.Run(name, func(t *testing.T) {
			list := mcpModernBody(1, "tools/list", nil)
			first := mcpListVia(t, x.h, ctx, list)
			names, search := mcpListedNames(first)
			for _, want := range []string{"browser_open", "browser_click", "computer_screenshot", "desktop_info", "shell_exec", "fs_read", "fs_write", "web_search", "web_fetch", "list_skills", "read_skill", "tool_search", "tool_execute"} {
				tool, ok := names[want]
				if !ok {
					t.Fatalf("%s not listed directly: %v", want, mapKeys(names))
				}
				if schema, _ := tool["inputSchema"].(map[string]any); schema["type"] != "object" {
					t.Fatalf("%s listed without its schema: %#v", want, tool)
				}
			}
			// The third-party server's tools stay behind tool_search, which names it.
			for listed := range names {
				if strings.HasPrefix(listed, "mcp__") {
					t.Fatalf("deferred third-party tool listed directly: %s", listed)
				}
			}
			if !strings.Contains(search, "third-party MCP servers connected here: Demo") || !strings.Contains(search, "browser (browser_*)") {
				t.Fatalf("tool_search description: %s", search)
			}
			// Stable: same list and revision on the next request.
			second := mcpListVia(t, x.h, ctx, mcpModernBody(2, "tools/list", nil))
			if string(raw(first["result"].(map[string]any)["tools"])) != string(raw(second["result"].(map[string]any)["tools"])) {
				t.Fatal("tools/list is not stable across requests")
			}
			p, _ := httpx.PrincipalFrom(ctx)
			req := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)
			r1, err1 := x.h.mcpCatalogRevision(req, p, x.space)
			r2, err2 := x.h.mcpCatalogRevision(req, p, x.space)
			if err1 != nil || err2 != nil || r1 != r2 || r1 == "" {
				t.Fatalf("revision unstable: %q %q %v %v", r1, r2, err1, err2)
			}
			// tool_execute still reaches a directly listed tool.
			call := mcpListVia(t, x.h, ctx, mcpModernBody(3, "tools/call", map[string]any{"name": "tool_execute", "arguments": map[string]any{"name": "list_skills", "arguments": map[string]any{}}}))
			if call["error"] != nil || !strings.Contains(string(raw(call["result"])), "skills") {
				t.Fatalf("tool_execute for a listed tool: %#v", call)
			}
		})
	}
}

func TestMCPToolSearchDescriptionWithoutDeferredServers(t *testing.T) {
	catalog := agentCatalog{Tools: []agentTool{directBuiltin("shell_exec", "Run a command.", map[string]any{})}}
	desc := mcpToolSearchDescription(catalog)
	if !strings.Contains(desc, "No third-party MCP server tools are waiting") || !strings.Contains(desc, "shell_exec") {
		t.Fatalf("description: %s", desc)
	}
	hidden := directBuiltin("fs_read", "Read.", map[string]any{})
	hidden.Exposure = "hidden"
	for _, tool := range compactMCPTools(agentCatalog{Tools: []agentTool{hidden}}) {
		if tool["name"] == "fs_read" {
			t.Fatal("hidden builtin listed")
		}
	}
}

func mapKeys[V any](m map[string]V) []string {
	out := []string{}
	for k := range m {
		out = append(out, k)
	}
	return out
}
