// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

// An OpenCode-like adapter lists the gateway's tools before it answers
// session/new, so session/new takes as long as the gateway's tools/list.
func TestACPSessionNewWithSlowUpstreamUsesToolsCache(t *testing.T) {
	slow := newMCPToolsUpstream(t, "slow", 3*time.Second)
	fake := &fakeACPAdapter{}
	manager, agent, session := acpAuthHarness(t, fake)
	h := manager.h
	h.acp = manager
	actor := acpMCPUser(t, h)
	insertMCPInstance(t, h.deps, "slow-inst", "tenant", nil, "slow", "Slow", map[string]any{"url": slow.URL})
	insertMCPBinding(t, h.deps, "slow-bind", "tenant", agent.SpaceID, "slow-inst")
	var listed atomic.Int32
	var gatewayTook atomic.Int64
	fake.onRPC = func(process string, rpc map[string]any, send func(any)) bool {
		if rpc["method"] == "initialize" {
			send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "result": map[string]any{"agentCapabilities": map[string]any{"mcpCapabilities": map[string]any{"http": true}}}})
			return true
		}
		if rpc["method"] != "session/new" {
			return false
		}
		params, _ := rpc["params"].(map[string]any)
		servers, _ := params["mcpServers"].([]any)
		if len(servers) != 1 {
			return false
		}
		server, _ := servers[0].(map[string]any)
		auth := server["headers"].([]any)[0].(map[string]any)["value"].(string)
		started := time.Now()
		router := chi.NewRouter()
		router.Handle("/mcp", http.HandlerFunc(h.mcpEntry))
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list", "params": map[string]any{"_meta": map[string]any{mcpMetaProtocolVersion: mcpProtocolVersion, mcpMetaClientInfo: map[string]any{"name": "opencode", "version": "1"}, mcpMetaClientCapabilities: map[string]any{}}}})
		req := httptest.NewRequest(http.MethodPost, "/mcp?tools=expanded", bytes.NewReader(body))
		req.Header.Set("Authorization", auth)
		req.Header.Set("MCP-Protocol-Version", mcpProtocolVersion)
		req.Header.Set("Mcp-Method", "tools/list")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		gatewayTook.Store(int64(time.Since(started)))
		if strings.Contains(w.Body.String(), "slow_read") {
			listed.Add(1)
		}
		return false
	}
	start := func() time.Duration {
		started := time.Now()
		rt, err := manager.ensure(httpx.WithPrincipal(context.Background(), actor), "tenant", agent.ID, session.ID)
		if err != nil {
			t.Fatal(err)
		}
		took := time.Since(started)
		rt.close(nil)
		return took
	}
	cold := start()
	coldGateway := time.Duration(gatewayTook.Load())
	if coldGateway > mcpToolsColdWait+700*time.Millisecond {
		t.Fatalf("cold session/new waited %v on the gateway's tools/list", coldGateway)
	}
	waitFor(t, "background tools/list", func() bool { return mcpCacheHas(h, "slow-inst") })
	warm := start()
	warmGateway := time.Duration(gatewayTook.Load())
	if warmGateway > 300*time.Millisecond || listed.Load() != 1 {
		t.Fatalf("warm session/new: gateway %v, listed %d", warmGateway, listed.Load())
	}
	t.Logf("session/new with a 3 s upstream: cold %v (gateway tools/list %v), warm %v (gateway tools/list %v)", cold.Round(time.Millisecond), coldGateway.Round(time.Millisecond), warm.Round(time.Millisecond), warmGateway.Round(time.Millisecond))
}
