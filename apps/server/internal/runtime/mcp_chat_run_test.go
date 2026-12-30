// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// Chat runs: tool_call_start carries MCP display metadata (never for built-in
// tools), and MCP resource links reach the transcript and the model as
// zakura-mcp:// URIs that read_mcp_resource accepts.
func TestChatRunMCPToolMetadataAndQualifiedResourceLinks(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	store := NewStore(d)
	ctx := context.Background()
	space, _ := store.CreateSpace(ctx, "tenant", Space{Name: "S", WorkspaceKind: "local"})
	agent, _ := store.CreateAgent(ctx, "tenant", Agent{Name: "A", SpaceID: space.ID})

	var readURI atomic.Value
	readURI.Store("")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req mcpTestRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		var result any = map[string]any{}
		switch req.Method {
		case "tools/list":
			result = map[string]any{"tools": []any{map[string]any{
				"name": "find", "title": "Find notes", "description": "Find notes",
				"inputSchema": map[string]any{"type": "object"},
				"annotations": map[string]any{"readOnlyHint": true, "openWorldHint": false, "vendorHint": "x"},
				"icons":       []any{map[string]any{"src": "https://icons.example/n.png", "mimeType": "image/png"}, map[string]any{"src": "javascript:alert(1)"}},
			}}}
		case "tools/call":
			result = map[string]any{"content": []any{map[string]any{"type": "resource_link", "uri": "file:///notes/a.md", "name": "a.md"}}}
		case "resources/read":
			uri, _ := req.Params["uri"].(string)
			readURI.Store(uri)
			result = map[string]any{"contents": []any{map[string]any{"uri": uri, "text": "note a"}}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	defer upstream.Close()
	insertAgentMCPInstance(t, d, "mcp1", "notes", "Notes", upstream.URL, agent.ID, map[string]any{"exposure": "direct"})

	var toolMessage atomic.Value
	toolMessage.Store("")
	var modelCalls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		if modelCalls.Add(1) == 1 {
			_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[`+
				`{"id":"m1","type":"function","function":{"name":"mcp__notes__find","arguments":"{}"}},`+
				`{"id":"b1","type":"function","function":{"name":"tool_search","arguments":"{\"query\":\"notes\"}"}}]},"finish_reason":"tool_calls"}]}`)
			return
		}
		msgs, _ := body["messages"].([]any)
		for _, item := range msgs {
			m, _ := item.(map[string]any)
			if m["role"] == "tool" && m["tool_call_id"] == "m1" {
				content, _ := m["content"].(string)
				toolMessage.Store(content)
			}
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"done"},"finish_reason":"stop"}]}`)
	}))
	defer model.Close()
	up, _ := store.CreateUpstream(ctx, "tenant", Upstream{Name: "model", Protocol: "openai", Config: raw(map[string]any{"baseUrl": model.URL})})
	_, _ = store.CreateRoute(ctx, "tenant", ModelRoute{Name: "default", Capability: "chat", UpstreamID: up.ID, Model: "m", Priority: 100, Weight: 100, IsDefault: true})

	h := &handler{deps: d, store: store}
	h.service = NewService(store)
	wireAgentToolService(h)
	session, _ := store.CreateSession(ctx, "tenant", "", agent.ID, Session{})
	run, _, err := h.service.StartTurn(ctx, "tenant", agent.ID, session.ID, "find notes", nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	waitForAgentRun(t, store, agent.ID, session.ID, run.ID)

	events, err := store.ListEvents(ctx, "tenant", agent.ID, session.ID, 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	starts, results := map[string]map[string]any{}, map[string]map[string]any{}
	for _, event := range events {
		payload := map[string]any{}
		_ = json.Unmarshal(event.Payload, &payload)
		id, _ := payload["toolCallId"].(string)
		switch event.Type {
		case "tool_call_start":
			starts[id] = payload
		case "tool_call_result":
			results[id] = payload
		}
	}
	mcpStart := starts["m1"]
	annotations, _ := mcpStart["annotations"].(map[string]any)
	icons, _ := mcpStart["icons"].([]any)
	if mcpStart["title"] != "Find notes" || annotations["readOnlyHint"] != true || annotations["openWorldHint"] != false || annotations["vendorHint"] != nil || len(icons) != 1 || icons[0].(map[string]any)["src"] != "https://icons.example/n.png" {
		t.Fatalf("MCP tool_call_start metadata: %#v", mcpStart)
	}
	if builtin := starts["b1"]; len(builtin) != 2 || builtin["name"] != "tool_search" {
		t.Fatalf("built-in tool_call_start must stay {toolCallId,name}: %#v", builtin)
	}

	qualified := encodeMCPResourceURI("mcp1", "file:///notes/a.md")
	resultText, _ := results["m1"]["resultText"].(string)
	modelText, _ := toolMessage.Load().(string)
	for name, text := range map[string]string{"transcript": resultText, "model": modelText} {
		if !strings.Contains(text, qualified) || strings.Contains(text, "file:///notes") {
			t.Fatalf("%s sees an unqualified resource link: %s", name, text)
		}
	}

	read, err := h.runReadMCPResource(ctx, "tenant", agent.ID, map[string]any{"uri": qualified})
	if err != nil || !strings.Contains(string(read), "note a") || readURI.Load() != "file:///notes/a.md" {
		t.Fatalf("read_mcp_resource with qualified URI: %s %v (upstream got %v)", read, err, readURI.Load())
	}
	if _, err := h.runReadMCPResource(ctx, "tenant", agent.ID, map[string]any{"uri": encodeMCPResourceURI("other-instance", "file:///x")}); err == nil {
		t.Fatal("qualified URI for an instance outside the agent's scope was read")
	}
}
