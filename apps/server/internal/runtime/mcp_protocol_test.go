// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

func mcpTestHandler(t *testing.T) *handler {
	t.Helper()
	d := testDeps(t)
	store := NewStore(d)
	h := &handler{deps: d, store: store}
	h.service = NewService(store)
	return h
}

func mcpTestInstance(rawURL string) mcpInstance {
	config, _ := json.Marshal(map[string]any{"url": rawURL})
	return mcpInstance{ID: "mcp", TenantID: "tenant", Config: config, Secret: json.RawMessage(`{}`)}
}

type mcpTestRequest struct {
	ID     any            `json:"id"`
	Method string         `json:"method"`
	Params map[string]any `json:"params"`
}

func TestMCPRPCSpeaksStatelessRevisionToModernServers(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	var paramHeader string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req mcpTestRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		meta, _ := req.Params["_meta"].(map[string]any)
		mu.Lock()
		seen = append(seen, req.Method)
		mu.Unlock()
		if req.Method == "initialize" || r.Header.Get("Mcp-Session-Id") != "" {
			t.Errorf("modern server received legacy traffic: %s", req.Method)
		}
		if r.Header.Get("MCP-Protocol-Version") != mcpProtocolVersion || meta[mcpMetaProtocolVersion] != mcpProtocolVersion || meta[mcpMetaClientInfo] == nil || meta[mcpMetaClientCapabilities] == nil || r.Header.Get("Mcp-Method") != req.Method {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": mcpErrHeaderMismatch, "message": "bad metadata"}})
			return
		}
		var result map[string]any
		switch req.Method {
		case "server/discover":
			result = map[string]any{"resultType": "complete", "supportedVersions": []string{mcpProtocolVersion}, "capabilities": map[string]any{"tools": map[string]any{}}, "_meta": map[string]any{mcpMetaServerInfo: map[string]any{"name": "modern", "version": "1"}}, "ttlMs": 0, "cacheScope": "public"}
		case "tools/list":
			result = map[string]any{"resultType": "complete", "tools": []any{
				map[string]any{"name": "query", "title": "Query", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"region": map[string]any{"type": "string", "x-mcp-header": "Region"}}}},
				map[string]any{"name": "broken", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"rows": map[string]any{"type": "array", "items": map[string]any{"type": "string", "x-mcp-header": "Row"}}}}},
			}}
		case "tools/call":
			if r.Header.Get("Mcp-Name") != "query" {
				t.Errorf("Mcp-Name header: %q", r.Header.Get("Mcp-Name"))
			}
			mu.Lock()
			paramHeader = r.Header.Get("Mcp-Param-Region")
			mu.Unlock()
			result = map[string]any{"resultType": "complete", "content": []any{map[string]any{"type": "text", "text": "ok"}}, "structuredContent": map[string]any{"rows": 1}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	defer upstream.Close()
	h := mcpTestHandler(t)
	inst := mcpTestInstance(upstream.URL)
	ctx := context.Background()
	info, err := h.mcpRPC(ctx, inst, "initialize", nil)
	if err != nil || !strings.Contains(string(info), `"protocolVersion":"`+mcpProtocolVersion+`"`) || !strings.Contains(string(info), `"name":"modern"`) {
		t.Fatalf("discover as initialize: %s %v", info, err)
	}
	listed, err := h.mcpRPC(ctx, inst, "tools/list", map[string]any{})
	if err != nil || !strings.Contains(string(listed), `"query"`) || strings.Contains(string(listed), `"broken"`) {
		t.Fatalf("invalid x-mcp-header tool must be dropped: %s %v", listed, err)
	}
	called, err := h.mcpRPC(ctx, inst, "tools/call", map[string]any{"name": "query", "arguments": json.RawMessage(`{"region":"us-west1"}`)})
	if err != nil || !strings.Contains(string(called), `"structuredContent"`) {
		t.Fatalf("tools/call: %s %v", called, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if paramHeader != "us-west1" {
		t.Fatalf("Mcp-Param-Region not mirrored: %q", paramHeader)
	}
	if strings.Join(seen, ",") != "server/discover,tools/list,tools/call" {
		t.Fatalf("unexpected request sequence: %v", seen)
	}
}

func TestMCPRPCFallsBackToLegacyHandshakeAndNegotiatesVersion(t *testing.T) {
	var mu sync.Mutex
	var modernAttempts, initializes int
	var requested string
	headers := map[string]string{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var req mcpTestRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		defer mu.Unlock()
		if v := r.Header.Get("MCP-Protocol-Version"); v == mcpProtocolVersion {
			// A 2025-03-26-era server: no recognized modern error body.
			modernAttempts++
			http.Error(w, "Bad Request: Server not initialized", http.StatusBadRequest)
			return
		}
		switch req.Method {
		case "initialize":
			initializes++
			requested, _ = req.Params["protocolVersion"].(string)
			w.Header().Set("Mcp-Session-Id", "s1")
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{}}})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		default:
			headers[req.Method] = r.Header.Get("MCP-Protocol-Version")
			if r.Header.Get("Mcp-Session-Id") != "s1" {
				http.Error(w, "Bad Request: missing session", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"tools": []any{}}})
		}
	}))
	defer upstream.Close()
	h := mcpTestHandler(t)
	inst := mcpTestInstance(upstream.URL)
	for i := 0; i < 2; i++ {
		if _, err := h.mcpRPC(context.Background(), inst, "tools/list", map[string]any{}); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if requested != mcpLegacyProtocolVersion || initializes != 2 || headers["tools/list"] != "2025-03-26" {
		t.Fatalf("legacy negotiation: requested=%q inits=%d header=%q", requested, initializes, headers["tools/list"])
	}
	if modernAttempts != 1 {
		t.Fatalf("legacy era should be cached per endpoint, modern attempts=%d", modernAttempts)
	}
}

func TestMCPRPCHandlesUnsupportedProtocolVersionError(t *testing.T) {
	run := func(supported []string) (int, error) {
		inits := 0
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req mcpTestRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Method == "initialize" {
				inits++
				_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}}})
				return
			}
			if req.Method == "notifications/initialized" {
				w.WriteHeader(http.StatusAccepted)
				return
			}
			if r.Header.Get("MCP-Protocol-Version") == mcpProtocolVersion {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": mcpUnsupportedVersionErrorFor(supported)})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"tools": []any{}}})
		}))
		defer upstream.Close()
		_, err := mcpTestHandler(t).mcpRPC(context.Background(), mcpTestInstance(upstream.URL), "tools/list", map[string]any{})
		return inits, err
	}
	if inits, err := run([]string{"2025-06-18"}); err != nil || inits != 1 {
		t.Fatalf("mutual legacy version should use initialize: inits=%d err=%v", inits, err)
	}
	if inits, err := run([]string{"2099-01-01"}); err == nil || inits != 0 || !strings.Contains(err.Error(), "2099-01-01") {
		t.Fatalf("no mutual version must fail without fallback: inits=%d err=%v", inits, err)
	}
}

func mcpUnsupportedVersionErrorFor(supported []string) map[string]any {
	return map[string]any{"code": mcpErrUnsupportedProtocol, "message": "Unsupported protocol version", "data": map[string]any{"supported": supported, "requested": mcpProtocolVersion}}
}

func TestMCPRPCRejectsUnknownNegotiatedVersionAndInputRequired(t *testing.T) {
	legacy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req mcpTestRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Method != "initialize" {
			http.Error(w, "session required", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"protocolVersion": "2024-11-05", "capabilities": map[string]any{}}})
	}))
	defer legacy.Close()
	if _, err := mcpTestHandler(t).mcpRPC(context.Background(), mcpTestInstance(legacy.URL), "tools/list", nil); err == nil || !strings.Contains(err.Error(), "2024-11-05") {
		t.Fatalf("unsupported negotiated version accepted: %v", err)
	}
	mrtr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req mcpTestRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"resultType": "input_required", "inputRequests": map[string]any{}}})
	}))
	defer mrtr.Close()
	if _, err := mcpTestHandler(t).mcpRPC(context.Background(), mcpTestInstance(mrtr.URL), "tools/call", map[string]any{"name": "x"}); err == nil || !strings.Contains(err.Error(), "input_required") {
		t.Fatalf("input_required result passed through: %v", err)
	}
}

func TestMCPRPCIgnoresEmptySSEPrimingEvents(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req mcpTestRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		id, _ := json.Marshal(req.ID)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "id: prime-1\nretry: 1000\ndata:\n\n")
		fmt.Fprint(w, ": keep-alive\n\n")
		fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/unknown/thing\",\"params\":{}}\n\n")
		fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"tools\":[{\"name\":\"echo\"}]}}\n\n", id)
	}))
	defer upstream.Close()
	result, err := mcpTestHandler(t).mcpRPC(context.Background(), mcpTestInstance(upstream.URL), "tools/list", map[string]any{})
	if err != nil || !strings.Contains(string(result), "echo") {
		t.Fatalf("SSE priming event broke the stream: %s %v", result, err)
	}
}

func TestListMCPToolDefinitionsTreatsEmptyCursorAsValid(t *testing.T) {
	var cursors []string
	var mu sync.Mutex
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req mcpTestRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		cursor, has := req.Params["cursor"].(string)
		mu.Lock()
		cursors = append(cursors, fmt.Sprintf("%v:%s", has, cursor))
		mu.Unlock()
		result := map[string]any{"tools": []any{map[string]any{"name": "first"}}, "nextCursor": ""}
		if has {
			result = map[string]any{"tools": []any{map[string]any{"name": "second"}}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	defer upstream.Close()
	tools, err := mcpTestHandler(t).listMCPToolDefinitions(context.Background(), mcpTestInstance(upstream.URL))
	if err != nil || len(tools) != 2 || tools[1]["name"] != "second" {
		t.Fatalf("empty cursor ended pagination: %v %v (requests %v)", tools, err, cursors)
	}
	// Older servers that repeat "" as their end marker still terminate.
	repeat := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req mcpTestRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"tools": []any{map[string]any{"name": "only"}}, "nextCursor": ""}})
	}))
	defer repeat.Close()
	tools, err = mcpTestHandler(t).listMCPToolDefinitions(context.Background(), mcpTestInstance(repeat.URL))
	if err != nil || len(tools) != 1 {
		t.Fatalf("repeated empty cursor: %v %v", tools, err)
	}
}

func TestMCPToolHeaderParamValidationAndEncoding(t *testing.T) {
	valid := map[string]any{"type": "object", "properties": map[string]any{
		"region": map[string]any{"type": "string", "x-mcp-header": "Region"},
		"nested": map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "integer", "x-mcp-header": "Id"}}},
	}}
	headers, err := mcpToolHeaderParams(valid)
	if err != nil || strings.Join(headers["Id"], ".") != "nested.id" || strings.Join(headers["Region"], ".") != "region" {
		t.Fatalf("valid headers: %v %v", headers, err)
	}
	for name, schema := range map[string]map[string]any{
		"number":    {"properties": map[string]any{"n": map[string]any{"type": "number", "x-mcp-header": "N"}}},
		"duplicate": {"properties": map[string]any{"a": map[string]any{"type": "string", "x-mcp-header": "X"}, "b": map[string]any{"type": "string", "x-mcp-header": "x"}}},
		"token":     {"properties": map[string]any{"a": map[string]any{"type": "string", "x-mcp-header": "Bad Name"}}},
		"anyOf":     {"anyOf": []any{map[string]any{"properties": map[string]any{"a": map[string]any{"type": "string", "x-mcp-header": "A"}}}}},
	} {
		if _, err := mcpToolHeaderParams(schema); err == nil {
			t.Fatalf("%s: invalid x-mcp-header accepted", name)
		}
	}
	for in, want := range map[string]string{"us-west1": "us-west1", "Hello, 世界": "=?base64?SGVsbG8sIOS4lueVjA==?=", " padded ": "=?base64?IHBhZGRlZCA=?=", "=?base64?literal?=": "=?base64?PT9iYXNlNjQ/bGl0ZXJhbD89?="} {
		if got := mcpEncodeHeaderValue(in); got != want {
			t.Fatalf("encode %q = %q, want %q", in, got, want)
		}
		if back, err := mcpDecodeHeaderValue(want); err != nil || back != in {
			t.Fatalf("decode %q = %q %v", want, back, err)
		}
	}
	if v, ok := mcpHeaderParamValue(map[string]any{"n": float64(42)}, []string{"n"}); !ok || v != "42" {
		t.Fatalf("integer header value: %q %v", v, ok)
	}
}

func TestMCPVersionNegotiationHelpers(t *testing.T) {
	if mcpNegotiateLegacyVersion("2025-03-26") != "2025-03-26" || mcpNegotiateLegacyVersion("2025-06-18") != "2025-06-18" || mcpNegotiateLegacyVersion("2024-11-05") != mcpLegacyProtocolVersion || mcpNegotiateLegacyVersion(mcpProtocolVersion) != mcpLegacyProtocolVersion {
		t.Fatal("legacy initialize negotiation")
	}
	if v, ok := mcpSelectVersion([]string{"2025-06-18", mcpProtocolVersion}); !ok || v != mcpProtocolVersion {
		t.Fatalf("select prefers newest mutual version: %q", v)
	}
	if _, ok := mcpSelectVersion([]string{"2024-11-05"}); ok {
		t.Fatal("2024-11-05 is not spoken")
	}
}

// mcpTestGatewayServer serves Zakura's own MCP endpoint for one Space.
func mcpTestGatewayServer(t *testing.T) (*handler, httpx.Principal) {
	t.Helper()
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req mcpTestRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		var result any = map[string]any{}
		switch req.Method {
		case "tools/list":
			result = map[string]any{"tools": []any{map[string]any{"name": "echo", "title": "Echo Title", "description": "echo", "inputSchema": map[string]any{"type": "object"}, "annotations": map[string]any{"readOnlyHint": true, "title": "Old"}, "icons": []any{map[string]any{"src": "https://icons.example/e.png", "mimeType": "image/png"}, map[string]any{"src": "javascript:alert(1)"}}}}}
		case "tools/call":
			result = map[string]any{"content": []any{map[string]any{"type": "resource_link", "uri": "file:///notes/a.md", "name": "a.md"}, map[string]any{"type": "resource", "resource": map[string]any{"uri": "file:///notes/b.md", "text": "b"}}}, "structuredContent": map[string]any{"ok": true}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(upstream.Close)
	store := NewStore(d)
	space, err := store.CreateSpace(context.Background(), "tenant", Space{Name: "S", WorkspaceKind: "local"})
	if err != nil {
		t.Fatal(err)
	}
	now := d.Clock()
	config, _ := json.Marshal(map[string]any{"url": upstream.URL, "exposure": "direct"})
	if _, err = d.DB.Exec(`INSERT INTO component_instances(id,tenant_id,component_type,component_ref,name,config_json,secret_json,status,created_at,updated_at) VALUES('inst-a','tenant','mcp','alpha-tools','alpha-tools',?,'{}','ready',?,?)`, string(config), now, now); err != nil {
		t.Fatal(err)
	}
	if _, err = d.DB.Exec(`INSERT INTO agent_bindings(id,tenant_id,space_id,agent_id,instance_id,created_at) VALUES(?,?,?,NULL,'inst-a',?)`, d.NewID(), "tenant", space.ID, now); err != nil {
		t.Fatal(err)
	}
	h := &handler{deps: d, store: store}
	h.service = NewService(store)
	h.hub = newRunnerHub(d)
	return h, httpx.Principal{TenantID: "tenant", UserID: "user-tenant-owner", Role: "owner", SpaceID: space.ID}
}

func mcpGatewayDo(h *handler, p httpx.Principal, body map[string]any, header http.Header) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(raw))
	req.Header.Set("Accept", "application/json")
	for k, v := range header {
		req.Header[k] = v
	}
	req = req.WithContext(httpx.WithPrincipal(req.Context(), p))
	rec := httptest.NewRecorder()
	h.mcpServer(rec, req)
	return rec
}

func mcpModernHeaders(method, name string) http.Header {
	h := http.Header{}
	h.Set("MCP-Protocol-Version", mcpProtocolVersion)
	h.Set("Mcp-Method", method)
	if name != "" {
		h.Set("Mcp-Name", mcpEncodeHeaderValue(name))
	}
	return h
}

func mcpModernBody(id any, method string, params map[string]any) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": mcpModernParams(params, mcpProtocolVersion, nil)}
}

func TestMCPGatewayServesModernRequestsStatelessly(t *testing.T) {
	h, p := mcpTestGatewayServer(t)
	decode := func(rec *httptest.ResponseRecorder) map[string]any {
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	rec := mcpGatewayDo(h, p, mcpModernBody(1, "server/discover", nil), mcpModernHeaders("server/discover", ""))
	result, _ := decode(rec)["result"].(map[string]any)
	versions, _ := result["supportedVersions"].([]any)
	if rec.Code != 200 || result["resultType"] != "complete" || len(versions) != 4 || versions[0] != mcpProtocolVersion || result["cacheScope"] != "private" || rec.Header().Get("Mcp-Session-Id") != "" {
		t.Fatalf("server/discover: %d %s", rec.Code, rec.Body.String())
	}
	if meta, _ := result["_meta"].(map[string]any); meta[mcpMetaServerInfo] == nil {
		t.Fatalf("serverInfo missing from result _meta: %s", rec.Body.String())
	}

	rec = mcpGatewayDo(h, p, mcpModernBody(2, "tools/list", nil), mcpModernHeaders("tools/list", ""))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"resultType":"complete"`) || !strings.Contains(rec.Body.String(), `"ttlMs":0`) {
		t.Fatalf("modern tools/list without session: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"title":"Echo Title"`) || !strings.Contains(rec.Body.String(), `"readOnlyHint":true`) || !strings.Contains(rec.Body.String(), "https://icons.example/e.png") || strings.Contains(rec.Body.String(), "javascript:") {
		t.Fatalf("tool title/annotations/icons not passed through safely: %s", rec.Body.String())
	}

	var toolName string
	var listed struct {
		Result struct {
			Tools []map[string]any `json:"tools"`
		} `json:"result"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &listed)
	for _, tool := range listed.Result.Tools {
		if name, _ := tool["name"].(string); strings.Contains(name, "echo") {
			toolName = name
		}
	}
	if toolName == "" {
		t.Fatalf("direct tool not listed: %s", rec.Body.String())
	}
	rec = mcpGatewayDo(h, p, mcpModernBody(3, "tools/call", map[string]any{"name": toolName, "arguments": map[string]any{}}), mcpModernHeaders("tools/call", toolName))
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `"structuredContent"`) || strings.Contains(body, "file:///notes") || strings.Count(body, "zakura-mcp://inst-a/") != 2 {
		t.Fatalf("tools/call must keep structuredContent and qualify resource URIs: %d %s", rec.Code, body)
	}

	for name, tc := range map[string]struct {
		body   map[string]any
		header http.Header
		status int
		code   float64
	}{
		"version header mismatch": {mcpModernBody(4, "tools/list", nil), func() http.Header {
			h := mcpModernHeaders("tools/list", "")
			h.Set("MCP-Protocol-Version", "2025-06-18")
			return h
		}(), 400, mcpErrHeaderMismatch},
		"missing Mcp-Method": {mcpModernBody(5, "tools/list", nil), func() http.Header { h := mcpModernHeaders("", ""); h.Del("Mcp-Method"); return h }(), 400, mcpErrHeaderMismatch},
		"Mcp-Name mismatch":  {mcpModernBody(6, "tools/call", map[string]any{"name": toolName}), mcpModernHeaders("tools/call", "other"), 400, mcpErrHeaderMismatch},
		"unsupported version": {map[string]any{"jsonrpc": "2.0", "id": 7, "method": "tools/list", "params": map[string]any{"_meta": map[string]any{mcpMetaProtocolVersion: "2099-01-01"}}}, func() http.Header {
			h := mcpModernHeaders("tools/list", "")
			h.Set("MCP-Protocol-Version", "2099-01-01")
			return h
		}(), 400, mcpErrUnsupportedProtocol},
		"unknown method": {mcpModernBody(8, "logging/setLevel", nil), mcpModernHeaders("logging/setLevel", ""), 404, -32601},
	} {
		rec := mcpGatewayDo(h, p, tc.body, tc.header)
		errObj, _ := decode(rec)["error"].(map[string]any)
		if rec.Code != tc.status || errObj["code"] != tc.code {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
		if tc.code == mcpErrUnsupportedProtocol {
			data, _ := errObj["data"].(map[string]any)
			if supported, _ := data["supported"].([]any); len(supported) != 4 || data["requested"] != "2099-01-01" {
				t.Fatalf("unsupported version data: %s", rec.Body.String())
			}
		}
	}
}

func TestMCPGatewayLegacyInitializeNegotiatesAndIgnoresNotifications(t *testing.T) {
	h, p := mcpTestGatewayServer(t)
	for requested, want := range map[string]string{"2025-03-26": "2025-03-26", "2025-06-18": "2025-06-18", "2025-11-25": "2025-11-25", "2024-11-05": mcpLegacyProtocolVersion, mcpProtocolVersion: mcpLegacyProtocolVersion} {
		rec := mcpGatewayDo(h, p, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": requested, "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "c", "version": "1"}}}, nil)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"protocolVersion":"`+want+`"`) || rec.Header().Get("Mcp-Session-Id") == "" || strings.Contains(rec.Body.String(), "resultType") {
			t.Fatalf("initialize %s: %d %s", requested, rec.Code, rec.Body.String())
		}
	}
	rec := mcpGatewayDo(h, p, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": "2025-06-18"}}, nil)
	sid := rec.Header().Get("Mcp-Session-Id")
	header := http.Header{}
	header.Set("Mcp-Session-Id", sid)
	header.Set("MCP-Protocol-Version", "2025-06-18")
	for _, method := range []string{"notifications/initialized", "notifications/cancelled", "notifications/roots/list_changed", "notifications/vendor/unknown"} {
		rec = mcpGatewayDo(h, p, map[string]any{"jsonrpc": "2.0", "method": method, "params": map[string]any{"requestId": 9, "extra": true}}, header)
		if rec.Code != http.StatusAccepted || rec.Body.Len() != 0 {
			t.Fatalf("notification %s: %d %s", method, rec.Code, rec.Body.String())
		}
	}
	rec = mcpGatewayDo(h, p, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list", "params": map[string]any{"unknownField": 1}}, header)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"tools"`) {
		t.Fatalf("legacy tools/list in session: %d %s", rec.Code, rec.Body.String())
	}
	header.Set("MCP-Protocol-Version", "1999-01-01")
	rec = mcpGatewayDo(h, p, map[string]any{"jsonrpc": "2.0", "id": 3, "method": "tools/list"}, header)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unsupported MCP-Protocol-Version header accepted: %d %s", rec.Code, rec.Body.String())
	}
}

func TestMCPGatewaySubscriptionsListenAcknowledgesHonoredFilter(t *testing.T) {
	h, p := mcpTestGatewayServer(t)
	raw, _ := json.Marshal(mcpModernBody("sub-1", "subscriptions/listen", map[string]any{"notifications": map[string]any{"toolsListChanged": true, "promptsListChanged": true}}))
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(raw)).WithContext(httpx.WithPrincipal(ctx, p))
	for k, v := range mcpModernHeaders("subscriptions/listen", "") {
		req.Header[k] = v
	}
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { h.mcpServer(rec, req); close(done) }()
	time.Sleep(200 * time.Millisecond)
	cancel()
	<-done
	body := rec.Body.String()
	first := strings.SplitN(strings.TrimPrefix(body, "event: message\ndata: "), "\n", 2)[0]
	var ack struct {
		Method string `json:"method"`
		Params struct {
			Meta          map[string]any `json:"_meta"`
			Notifications map[string]any `json:"notifications"`
		} `json:"params"`
	}
	if err := json.Unmarshal([]byte(first), &ack); err != nil || ack.Method != "notifications/subscriptions/acknowledged" || ack.Params.Meta[mcpMetaSubscriptionID] != "sub-1" || ack.Params.Notifications["toolsListChanged"] != true || ack.Params.Notifications["promptsListChanged"] != nil {
		t.Fatalf("listen acknowledgment: %s", body)
	}
	if rec.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("listen content type: %q", rec.Header().Get("Content-Type"))
	}
}

func TestMCPEntryChallengeNamesRequestedResource(t *testing.T) {
	h := mcpTestHandler(t)
	for _, tc := range []struct{ path, auth string }{{"/mcp/spaces/demo", ""}, {"/mcp", "Bearer not-a-valid-token"}} {
		req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(`{}`))
		if tc.auth != "" {
			req.Header.Set("Authorization", tc.auth)
		}
		rec := httptest.NewRecorder()
		h.mcpEntry(rec, req)
		challenge := rec.Header().Get("WWW-Authenticate")
		params := parseBearerChallenge(challenge)
		if rec.Code != http.StatusUnauthorized || params["resource_metadata"] != strings.TrimRight(h.deps.PublicURL, "/")+"/.well-known/oauth-protected-resource"+tc.path || params["scope"] != "mcp" {
			t.Fatalf("%s: %d challenge=%q", tc.path, rec.Code, challenge)
		}
	}
}
