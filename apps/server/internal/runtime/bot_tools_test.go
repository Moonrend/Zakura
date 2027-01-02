// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func TestBotToolCatalogParity(t *testing.T) {
	base := agentCatalog{Tools: builtinToolDefinitions(Agent{EnableMemory: true}, true, true, platformWebToolDefaults{webSearchEnabled: true, webFetchEnabled: true})}
	base.Tools = append(base.Tools,
		agentTool{Name: "mcp__notes__read", Kind: "mcp", Exposure: "direct"},
		agentTool{Name: "mcp__notes__find", Kind: "mcp", Exposure: "deferred", ServerRef: "notes"},
		agentTool{Name: "mcp__notes__hidden", Kind: "mcp", Exposure: "hidden"})
	view := func(ctx context.Context, platform string, catalog agentCatalog) agentCatalog {
		return sessionToolCatalog(ctx, Session{Kind: "system", Origin: raw(botOrigin{BotMode: true, Platform: platform})}, catalog)
	}
	ctx := t.Context()
	main := view(ctx, "zakurabot", base)
	want := sessionToolCatalog(ctx, Session{Kind: "chat"}, base)
	want.Tools = append(want.Tools, botWorkTool())
	if !reflect.DeepEqual(declaredTools(main, nil, nil), declaredTools(want, nil, nil)) || renderServerHints(main) != renderServerHints(want) {
		t.Fatal("Bot main must keep every Agent declaration and MCP hint, plus bot_work")
	}
	worker := view(ctx, "bot-work", base)
	for _, c := range []agentCatalog{main, worker} {
		names := reachableToolNames(c, nil)
		for _, name := range []string{"shell_exec", "fs_read", "browser_open", "list_skills", "codemode", "tool_search", "tool_execute", "mcp__notes__read", "mcp__notes__find"} {
			if !names[name] {
				t.Errorf("missing %s", name)
			}
		}
		if names["mcp__notes__hidden"] || !reflect.DeepEqual(discoverTools(c.Tools, nil, toolDiscoveryQuery{}), discoverTools(base.Tools, nil, toolDiscoveryQuery{})) {
			t.Fatal("Bot discovery differs from the Agent's MCP search")
		}
	}
	for _, name := range []string{"bot_work", "delegate_agent", "chat_reply", "chat_dm", "acp_task"} {
		if discoverTools(worker.Tools, nil, toolDiscoveryQuery{Names: []string{name}}).Total != 0 {
			t.Errorf("worker can rediscover %s", name)
		}
	}
	disabled := context.WithValue(ctx, disabledToolsKey{}, map[string]bool{"delegate_agent": true})
	if discoverTools(view(disabled, "zakurabot", base).Tools, disabledToolsFromContext(disabled), toolDiscoveryQuery{Names: []string{"acp_task", "delegate_agent", "bot_work"}}).Total != 0 {
		t.Fatal("disabled delegation surfaced in discovery")
	}
	if !reflect.DeepEqual(view(ctx, "zakurabot", sandboxAgentCatalog()), sandboxAgentCatalog()) || reachableToolNames(view(ctx, "agent-peer", base), nil)["tool_execute"] {
		t.Fatal("sandbox or peer inbox gained additional tools")
	}
	if reachableToolNames(base, nil)["bot_work"] || !reachableToolNames(base, nil)["acp_task"] {
		t.Fatal("session filtering modified the shared catalog")
	}
}

func TestBotSearchAndExecuteDeferredMCP(t *testing.T) {
	for _, tc := range []struct {
		scenario, wantResult string
		wantCalls            int32
	}{
		{"allowed", "echoed", 1},
		{"worker", "echoed", 1},
		{"disabled", "unavailable", 0},
		{"denied", "denied by approval policy", 0},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			testBotDeferredMCP(t, tc.scenario, tc.wantResult, tc.wantCalls)
		})
	}
}

func testBotDeferredMCP(t *testing.T, scenario, wantResult string, wantCalls int32) {
	const name = "mcp__echo__echo"
	disabled := scenario == "disabled"
	var calls atomic.Int32
	h, ctx, main := botWorkHarness(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		names := requestToolNames(body)
		if !containsToolName(names, "tool_search") || !containsToolName(names, "tool_execute") || !containsToolName(names, "list_skills") || containsToolName(names, name) {
			t.Errorf("unexpected Bot declarations: %v", names)
		}
		if strings.Contains(systemMessageContent(body), "mcp__echo") == disabled {
			t.Errorf("unexpected MCP hint visibility for %s", scenario)
		}
		switch calls.Add(1) {
		case 1:
			_, _ = io.WriteString(w, toolCallCompletion("search", "tool_search", map[string]any{"query": "echo", "includeSchemas": true}))
		case 2:
			var result toolDiscoveryResult
			if err := json.Unmarshal([]byte(toolMessageContent(body)), &result); err != nil {
				t.Error(err)
			} else if disabled {
				if result.Total != 0 || len(result.Tools) != 0 {
					t.Errorf("disabled tool returned by search: %s", toolMessageContent(body))
				}
			} else if len(result.Tools) != 1 || result.Tools[0].Name != name || result.Tools[0].InputSchema == nil {
				t.Errorf("Bot search result: %s", toolMessageContent(body))
			}
			_, _ = io.WriteString(w, toolCallCompletion("execute", "tool_execute", map[string]any{"name": name, "arguments": map[string]string{"value": "hello"}}))
		case 3:
			if !strings.Contains(toolMessageContent(body), wantResult) {
				t.Errorf("Bot execution result: %s", toolMessageContent(body))
			}
			_, _ = io.WriteString(w, textCompletion("done"))
		}
	})
	h.service.catalogProvider = h.cachedAgentToolCatalog
	h.service.toolRunner = h.dispatchAgentTool
	h.service.toolAuthorizer = h.authorizeAgentTool
	if _, err := h.deps.DB.Exec(`UPDATE spaces SET runtime_node_id='fixture-node',enable_computer=TRUE WHERE id=?`, sessionBotOrigin(main).SpaceID); err != nil {
		t.Fatal(err)
	}
	fake := newFakeMCP()
	t.Cleanup(fake.close)
	insertAgentMCPInstance(t, h.deps, "mcp1", "echo", "Echo", fake.server.URL, main.AgentID, nil)
	var options json.RawMessage
	switch scenario {
	case "disabled":
		options = raw(map[string]any{"disabledTools": []string{name}})
	case "denied":
		if err := h.deps.Gorm.Table("spaces").Where("id=?", sessionBotOrigin(main).SpaceID).Update("config_json", `{"approvals":{"policy":"allow_all","alwaysDeny":["mcp__echo__echo"]}}`).Error; err != nil {
			t.Fatal(err)
		}
	}
	if scenario == "worker" {
		taskCommand(t, h, ctx, main, botWorkCommand{Action: "start", RequestID: "mcp", Content: "find and call echo"})
		awaitWork(t, h, ctx, main, "completed", 1)
	} else {
		run, _, err := h.service.StartTurn(ctx, "tenant", main.AgentID, main.ID, "find and call echo", nil, options, false)
		if err != nil {
			t.Fatal(err)
		}
		waitForAgentRun(t, h.store, main.AgentID, main.ID, run.ID)
	}
	if calls.Load() != 3 || fake.callCalls.Load() != wantCalls {
		t.Fatalf("model calls %d, MCP calls %d", calls.Load(), fake.callCalls.Load())
	}
}
