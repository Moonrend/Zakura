// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestACPCodexStateNormalizationCommandHintsAndModelSwitch(t *testing.T) {
	fake := &fakeACPAdapter{}
	var setConfigCalls []map[string]any
	fake.onRPC = func(_ string, rpc map[string]any, send func(any)) bool {
		switch rpc["method"] {
		case "session/new":
			send(map[string]any{
				"jsonrpc": "2.0",
				"id":      rpc["id"],
				"result": map[string]any{
					"sessionId": "codex-sess-1",
					"modes": map[string]any{
						"currentModeId": "agent",
						"availableModes": []any{
							map[string]any{"id": "read-only", "name": "Ask for approval"},
							map[string]any{"id": "agent", "name": "Approve for me"},
						},
					},
					"configOptions": []any{
						map[string]any{
							"id": "model", "name": "Model", "category": "model", "type": "select",
							"currentValue": "opencode-go/deepseek-v4.1-flash",
							"options": []any{
								map[string]any{"value": "opencode-go/deepseek-v4.1-flash", "name": "DeepSeek V4.1 Flash"},
								map[string]any{"value": "opencode-go/fast-chat", "name": "Fast Chat"},
							},
						},
						map[string]any{
							"id": "reasoning_effort", "name": "Reasoning effort", "category": "thought_level", "type": "select",
							"currentValue": "medium",
							"options": []any{
								map[string]any{"value": "low", "name": "Low"},
								map[string]any{"value": "medium", "name": "Medium"},
								map[string]any{"value": "high", "name": "High"},
							},
						},
					},
				},
			})
			return true
		case "session/set_config_option":
			params, _ := rpc["params"].(map[string]any)
			setConfigCalls = append(setConfigCalls, params)
			if params["configId"] == "model" && params["value"] == "opencode-go/fast-chat" {
				// Non-reasoning model omits reasoning_effort from returned configOptions.
				send(map[string]any{
					"jsonrpc": "2.0",
					"id":      rpc["id"],
					"result": map[string]any{
						"configOptions": []any{
							map[string]any{
								"id": "model", "name": "Model", "category": "model", "type": "select",
								"currentValue": "opencode-go/fast-chat",
								"options": []any{
									map[string]any{"value": "opencode-go/deepseek-v4.1-flash", "name": "DeepSeek V4.1 Flash"},
									map[string]any{"value": "opencode-go/fast-chat", "name": "Fast Chat"},
								},
							},
						},
					},
				})
				return true
			}
			return false
		}
		return false
	}

	manager, agent, session := acpAuthHarness(t, fake)
	rt, err := manager.ensure(context.Background(), "tenant", agent.ID, session.ID)
	if err != nil {
		t.Fatal(err)
	}

	snap := rt.snapshot()
	models, _ := snap["models"].(map[string]any)
	avail, _ := models["available"].([]any)
	if models["currentId"] != "opencode-go/deepseek-v4.1-flash" || models["configId"] != "model" || len(avail) != 2 {
		t.Fatalf("models not normalized: %#v", models)
	}
	firstModel, _ := avail[0].(map[string]any)
	if firstModel["id"] != "opencode-go/deepseek-v4.1-flash" || firstModel["name"] != "DeepSeek V4.1 Flash" {
		t.Fatalf("model option missing normalized id/name: %#v", firstModel)
	}
	reasoning, _ := snap["reasoning"].(map[string]any)
	if reasoning == nil || reasoning["current"] != "medium" || reasoning["configId"] != "reasoning_effort" {
		t.Fatalf("reasoning not populated from configOptions: %#v", reasoning)
	}

	// Verify command input hints are preserved.
	rt.handleUpdate(map[string]any{
		"sessionId": "codex-sess-1",
		"update": map[string]any{
			"sessionUpdate": "available_commands_update",
			"availableCommands": []any{
				map[string]any{"name": "review-branch", "description": "Review branch", "input": map[string]any{"hint": "branch name"}},
				map[string]any{"name": "status", "description": "Show status", "input": nil},
			},
		},
	})
	snap = rt.snapshot()
	cmds, _ := snap["availableCommands"].([]any)
	if len(cmds) != 2 {
		t.Fatalf("expected 2 commands, got %#v", cmds)
	}
	rawCmds, _ := json.Marshal(cmds)
	if !strings.Contains(string(rawCmds), `"hint":"branch name"`) || !strings.Contains(string(rawCmds), `"input":null`) {
		t.Fatalf("command input hints not preserved: %s", rawCmds)
	}

	// Switch to non-reasoning model: must use session/set_config_option and clear reasoning.
	if err := rt.patch(context.Background(), map[string]any{"modelId": "opencode-go/fast-chat"}); err != nil {
		t.Fatal(err)
	}
	if len(setConfigCalls) != 1 || setConfigCalls[0]["configId"] != "model" || setConfigCalls[0]["value"] != "opencode-go/fast-chat" {
		t.Fatalf("expected session/set_config_option for category=model, got %#v", setConfigCalls)
	}
	snap = rt.snapshot()
	if snap["models"].(map[string]any)["currentId"] != "opencode-go/fast-chat" {
		t.Fatalf("model did not update: %#v", snap["models"])
	}
	if snap["reasoning"] != nil {
		t.Fatalf("reasoning should be cleared for non-reasoning model: %#v", snap["reasoning"])
	}
}

func TestACPTurnErrorDoesNotPoisonSessionAndRestoresSelectedModelOnReload(t *testing.T) {
	failFirstPrompt := true
	var setConfigModels []string
	fake := &fakeACPAdapter{}
	fake.onRPC = func(_ string, rpc map[string]any, send func(any)) bool {
		switch rpc["method"] {
		case "session/new", "session/load":
			// Adapter always boots with the stale default model until switched.
			send(map[string]any{
				"jsonrpc": "2.0",
				"id":      rpc["id"],
				"result": map[string]any{
					"sessionId": "opencode-sess-1",
					"configOptions": []any{
						map[string]any{
							"id": "model", "name": "Model", "category": "model", "type": "select",
							"currentValue": "zakura/codex/gpt-5.6-luna",
							"options": []any{
								map[string]any{"value": "zakura/codex/gpt-5.6-luna", "name": "Codex GPT-5.6 Luna"},
								map[string]any{"value": "zakura/deepseek-flash", "name": "DeepSeek Flash"},
							},
						},
					},
				},
			})
			return true
		case "session/set_config_option":
			params, _ := rpc["params"].(map[string]any)
			val, _ := params["value"].(string)
			setConfigModels = append(setConfigModels, val)
			send(map[string]any{
				"jsonrpc": "2.0",
				"id":      rpc["id"],
				"result": map[string]any{
					"configOptions": []any{
						map[string]any{
							"id": "model", "name": "Model", "category": "model", "type": "select",
							"currentValue": val,
							"options": []any{
								map[string]any{"value": "zakura/codex/gpt-5.6-luna", "name": "Codex GPT-5.6 Luna"},
								map[string]any{"value": "zakura/deepseek-flash", "name": "DeepSeek Flash"},
							},
						},
					},
				},
			})
			return true
		case "session/prompt":
			if failFirstPrompt {
				failFirstPrompt = false
				send(map[string]any{
					"jsonrpc": "2.0",
					"id":      rpc["id"],
					"error": map[string]any{
						"code":    -32603,
						"message": "Internal error: No available channel for model codex/gpt-5.6-luna under group default (distributor)",
					},
				})
				return true
			}
			send(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "opencode-sess-1", "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "hello"}}}})
			send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "result": map[string]any{"stopReason": "end_turn"}})
			return true
		}
		return false
	}

	manager, agent, session := acpAuthHarness(t, fake)
	ctx := context.Background()
	rt, err := manager.ensure(ctx, "tenant", agent.ID, session.ID)
	if err != nil {
		t.Fatal(err)
	}

	// 1. First prompt fails with an upstream model error (-32603): turn fails,
	//    but the live ACP runtime remains idle without persisting a startup error.
	run1, err := manager.h.store.StartRun(ctx, "tenant", agent.ID, session.ID, "hi", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = rt.prompt(ctx, run1.ID, "hi")
	if err == nil || !strings.Contains(err.Error(), "codex/gpt-5.6-luna") {
		t.Fatalf("expected prompt error, got %v", err)
	}
	snap := rt.snapshot()
	if snap["state"] != "idle" || snap["error"] != nil {
		t.Fatalf("turn error poisoned runtime snapshot: %#v", snap)
	}

	// 2. Switching model to zakura/deepseek-flash persists sess.Model and normalized OpenCode config.
	if err := rt.patch(ctx, map[string]any{"modelId": "zakura/deepseek-flash"}); err != nil {
		t.Fatal(err)
	}
	stored, err := manager.h.store.GetSession(ctx, "tenant", agent.ID, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Model == nil || *stored.Model != "zakura/deepseek-flash" {
		t.Fatalf("expected selected ACP model persisted on session, got %#v", stored.Model)
	}
	files, _ := acpRuntimeFiles("/workspace/.zakura/acp/opencode/home", acpSetup{
		ID:            "opencode",
		Enabled:       true,
		ModelProvider: "zakura",
		Managed:       map[string]string{"zakura_api_key": "zak_acp_key", "zakura_base_url": "https://zakura.example/v1"},
	}, []acpGatewayModel{{ID: "codex/gpt-5.6-luna"}, {ID: "deepseek-flash"}}, acpSessionPreferredModel(stored))
	foundOpenCodeCfg := false
	for _, f := range files {
		if strings.HasSuffix(f.Path, "/.config/opencode/zakura.json") {
			foundOpenCodeCfg = true
			if !strings.Contains(f.Content, `"model":"zakura/deepseek-flash"`) || strings.Contains(f.Content, `"zakura/zakura/`) {
				t.Fatalf("unexpected OpenCode config for prefixed preferred model: %s", f.Content)
			}
		}
	}
	if !foundOpenCodeCfg {
		t.Fatal("missing OpenCode config file")
	}

	// 3. Server graceful shutdown (closeAll) preserves resumability and restores zakura/deepseek-flash on reload.
	manager.closeAll()
	manager2 := newACPRuntimeManager(manager.h)
	afterShutdownSnap, err := manager2.snapshot(ctx, "tenant", agent.ID, session.ID)
	if err != nil || afterShutdownSnap != nil {
		t.Fatalf("graceful server shutdown should allow ensure recovery instead of pinning closed/error snapshot: %#v %v", afterShutdownSnap, err)
	}
	rt2, err := manager2.ensure(ctx, "tenant", agent.ID, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer manager2.closeAll()
	snap2 := rt2.snapshot()
	if snap2["state"] != "idle" || snap2["error"] != nil {
		t.Fatalf("reloaded runtime not healthy: %#v", snap2)
	}
	if snap2["models"].(map[string]any)["currentId"] != "zakura/deepseek-flash" {
		t.Fatalf("reloaded runtime lost user-selected model: %#v", snap2["models"])
	}
}
