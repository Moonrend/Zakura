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
