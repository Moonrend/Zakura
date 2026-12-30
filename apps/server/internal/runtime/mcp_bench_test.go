// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// BenchmarkMCPRPCToolsCall measures one plain upstream tools/call through
// mcpRPC against a modern (stateless) fake server: the hot path every agent
// MCP tool call takes.
func BenchmarkMCPRPCToolsCall(b *testing.B) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req mcpTestRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"resultType": "complete", "content": []any{map[string]any{"type": "text", "text": "ok"}}}})
	}))
	defer upstream.Close()
	d := testDepsTB(b)
	store := NewStore(d)
	h := &handler{deps: d, store: store}
	h.service = NewService(store)
	inst := mcpTestInstance(upstream.URL)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := h.mcpRPC(ctx, inst, "tools/call", map[string]any{"name": "echo", "arguments": json.RawMessage(`{"value":"hi"}`)}); err != nil {
			b.Fatal(err)
		}
	}
}
