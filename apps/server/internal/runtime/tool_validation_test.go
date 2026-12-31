// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
)

func TestToolArgumentSchemaValidation(t *testing.T) {
	tool := agentTool{Name: "fixture", InputSchema: map[string]any{
		"type": "object", "required": []string{"count", "mode"}, "additionalProperties": false,
		"properties": map[string]any{"count": map[string]any{"$ref": "#/$defs/count"}, "mode": map[string]any{"enum": []string{"read", "write"}}},
		"$defs":      map[string]any{"count": map[string]any{"type": "integer", "minimum": 1}},
	}}
	for _, input := range []string{`null`, `[]`, `1`, `{}`, `{"count":1.2,"mode":"read"}`, `{"count":"1","mode":"read"}`, `{"count":1,"mode":"other"}`, `{"count":1,"mode":"read","extra":true}`} {
		if err := validateToolArguments(tool, json.RawMessage(input)); err == nil {
			t.Fatalf("accepted %s", input)
		}
	}
	if err := validateToolArguments(tool, json.RawMessage(`{"count":9007199254740993,"mode":"read"}`)); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"https://example.invalid/schema.json", "file:///etc/passwd"} {
		tool.InputSchema = map[string]any{"$ref": ref}
		if err := validateToolArguments(tool, json.RawMessage(`{}`)); err == nil || !strings.Contains(err.Error(), "external tool schema reference is disabled") {
			t.Fatalf("external ref %s: %v", ref, err)
		}
	}
	for _, tool := range builtinToolDefinitions(Agent{EnableMemory: true}, true, true, defaultPlatformWebToolDefaults()) {
		err := validateToolArguments(tool, json.RawMessage(`{}`))
		if err != nil && strings.Contains(err.Error(), "invalid schema for tool") {
			t.Errorf("%s: %v", tool.Name, err)
		}
	}
}

func assertCompleteSchemaTree(t *testing.T, toolName, path string, schema map[string]any) {
	t.Helper()
	if len(schema) == 0 {
		t.Fatalf("%s (%s): empty schema node", toolName, path)
	}
	hasValidType := false
	switch typ := schema["type"].(type) {
	case string:
		hasValidType = strings.TrimSpace(typ) != ""
	case []string:
		hasValidType = len(typ) > 0
	case []any:
		hasValidType = len(typ) > 0
	}
	if !hasValidType {
		t.Errorf("%s (%s): missing type in %#v", toolName, path, schema)
	}
	if path != "input" && path != "output" && !strings.HasSuffix(path, "[]") {
		desc, _ := schema["description"].(string)
		if strings.TrimSpace(desc) == "" {
			t.Errorf("%s (%s): missing description", toolName, path)
		}
	}
	props, hasProps := schema["properties"].(map[string]any)
	var reqNames []string
	switch req := schema["required"].(type) {
	case []string:
		reqNames = req
	case []any:
		for _, item := range req {
			if s, ok := item.(string); ok {
				reqNames = append(reqNames, s)
			}
		}
	}
	for _, r := range reqNames {
		if !hasProps || props[r] == nil {
			t.Errorf("%s (%s): required key %q missing from properties", toolName, path, r)
		}
	}
	for key, rawProp := range props {
		prop, ok := rawProp.(map[string]any)
		if !ok || prop == nil {
			t.Errorf("%s (%s.%s): property schema is not an object: %#v", toolName, path, key, rawProp)
			continue
		}
		assertCompleteSchemaTree(t, toolName, path+"."+key, prop)
	}
	isArray := schema["type"] == "array"
	if types, ok := schema["type"].([]string); ok {
		for _, typ := range types {
			if typ == "array" {
				isArray = true
			}
		}
	}
	if isArray {
		items, ok := schema["items"].(map[string]any)
		if !ok || len(items) == 0 {
			t.Errorf("%s (%s): array schema missing items", toolName, path)
		} else {
			assertCompleteSchemaTree(t, toolName, path+"[]", items)
		}
	}
}

func TestAllBuiltinToolsCompleteInputAndOutputSchemas(t *testing.T) {
	noStructuredObjectOutput := map[string]bool{
		"web_search":   true,
		"web_fetch":    true,
		"space_bots":   true,
		"tool_execute": true,
	}
	samples := map[string]string{
		"list_computers":              `{"computers":[{"id":"srv","spaceId":"sp","name":"Server","provider":"server","role":"server","capabilities":["commands","files"],"idleSeconds":300,"maxLifetimeSeconds":3600,"workspaceKind":"container"}],"defaultComputerId":"srv","serverComputerId":"srv"}`,
		"memory_search":               `{"results":[{"id":"m1","content":"prefers concise answers","layer":"preference","pinned":true,"importance":"4","createdAt":"2026-01-01T00:00:00Z","tags":["preference"],"score":0.91}]}`,
		"memory_remember":             `{"id":"m1","layer":"preference","stored":true}`,
		"fs_list":                     `{"path":"/","entries":[{"name":"README.md","path":"/README.md","size":128,"mode":"0644","modTime":"2026-01-01T00:00:00Z","isDir":false}]}`,
		"fs_read":                     `{"path":"/README.md","content":"# Hello","size":7}`,
		"fs_write":                    `{"path":"/README.md","written":true}`,
		"shell_exec":                  `{"stdout":"ok\n","stderr":"","exitCode":0,"executionMode":"host","isolated":true,"restrictedPolicyApplied":false,"timedOut":false,"cancelled":false,"truncated":false}`,
		"codemode":                    `{"output":["done"],"wallMs":12,"truncated":false}`,
		"apply_patch":                 `{"applied":true,"stdout":""}`,
		"computer_screenshot":         `{"path":"/workspace/.zakura/screenshots/shot-1.png","size":2048}`,
		"computer_click":              `{"ok":true,"x":100,"y":200}`,
		"computer_type":               `{"ok":true,"typed":5}`,
		"computer_key":                `{"ok":true,"key":"Return"}`,
		"desktop_info":                `{"geometry":"1280 720","focusedWindow":"Terminal","uptime":"up 1 hour","display":":99"}`,
		"browser_open":                `{"ok":true,"url":"https://example.com","title":"Example","text":"Hello","textTruncated":false,"elements":[{"ref":"e1","role":"a","name":"More","href":"https://example.com/more"}],"elementsTruncated":false}`,
		"browser_snapshot":            `{"ok":true,"url":"https://example.com","title":"Example","text":"Hello","elements":[{"ref":"e2","role":"input","name":"Search","type":"search","value":"q"}]}`,
		"browser_click":               `{"ok":true,"clicked":"e1","url":"https://example.com/more","title":"Example"}`,
		"browser_type":                `{"ok":true,"typed":4,"submitted":true,"url":"https://example.com","title":"Example"}`,
		"browser_back":                `{"ok":true,"url":"https://example.com","title":"Example"}`,
		"browser_screenshot":          `{"ok":true,"url":"https://example.com","title":"Example","width":1280,"height":720,"mimeType":"image/jpeg","path":"/workspace/.zakura/screenshots/browser-1.jpg"}`,
		"chat_read_file":              `{"name":"notes.txt","size":5,"nextOffset":5,"eof":true,"text":"hello"}`,
		"chat_reply":                  `{"sent":true,"messageId":"bot:r:c","seq":3}`,
		"chat_react":                  `{"reacted":true,"messageId":"m1","emoji":"👍"}`,
		"chat_skip":                   `{"skipped":true}`,
		"chat_group_send":             `{"sent":true,"groupId":"grp_1","groupName":"Dev","messageId":"bot:r:c","seq":9}`,
		"chat_dm":                     `{"sent":true,"userId":"u1","agentId":"a1","sessionId":"s1","messageId":"botdm:r:c"}`,
		"bot_talk":                    `{"sent":true,"replied":true,"skipped":false,"reply":"aligned","reason":"","messageId":"peer:r:c","replyId":"peer:r2:c2","peerAgentId":"a2","peerName":"Peer","peerSessionId":"peer-1"}`,
		"ask_user":                    `{"requestId":"q1","status":"answered","summary":"User selected: yes","selected":["yes"]}`,
		"list_sessions":               `{"sessions":[{"id":"s1","title":"Chat","kind":"chat","status":"active","model":"gpt","createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z"}]}`,
		"search_sessions":             `{"query":"alpha","source":"agent","sessions":[{"id":"s1","title":"Chat","kind":"chat","status":"active","model":"","snippet":"alpha","matchType":"user_message","seq":1,"createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z"}]}`,
		"get_messages":                `{"sessionId":"s1","messages":[{"seq":1,"role":"user","content":"hi","createdAt":"2026-01-01T00:00:00Z"}]}`,
		"import_session":              `{"sessionId":"s2","imported":2}`,
		"list_routines":               `{"routines":[{"id":"rt1","name":"Daily","enabled":true,"schedule":"@daily","nextRunAt":"2026-01-02T00:00:00Z","lastRunAt":null,"lastStatus":null,"bypassToolApproval":false}]}`,
		"create_routine":              `{"id":"rt1","name":"Daily","schedule":"@daily","nextRunAt":"2026-01-02T00:00:00Z","bypassToolApproval":false}`,
		"update_routine":              `{"id":"rt1","enabled":true,"schedule":"@hourly","nextRunAt":"2026-01-01T01:00:00Z","bypassToolApproval":false}`,
		"pause_routine":               `{"id":"rt1","enabled":false}`,
		"delete_routine":              `{"deleted":true,"id":"rt1"}`,
		"run_routine":                 `{"runId":"ar1","id":"ar1","sessionId":"s1","status":"running","prompt":"check"}`,
		"list_automation_runs":        `{"runs":[{"id":"ar1","kind":"manual","status":"completed","prompt":"check","resultText":"ok","error":null,"createdAt":"2026-01-01T00:00:00Z"}]}`,
		"delegate_agent":              `{"childSessionId":"cs1","childAgentId":"a2","status":"completed","response":"done"}`,
		"acp_agents":                  `{"id":"my-agent","deleted":false}`,
		"acp_task":                    `{"executors":[{"profileId":"runner","online":true}]}`,
		"bot_work":                    `{"tasks":[{"id":"s1","title":"Review","status":"running","queued":1,"runId":"r1","updatedAt":"2026-01-01T00:00:00Z"}]}`,
		"list_mcp_resources":          `{"resources":[{"server":"Docs","uri":"docs://a","name":"A"}]}`,
		"list_mcp_resource_templates": `{"templates":[{"server":"Docs","uriTemplate":"docs://{id}","name":"Doc"}]}`,
		"read_mcp_resource":           `{"server":"Docs","uri":"docs://a","contents":[{"uri":"docs://a","mimeType":"text/plain","text":"hello"}]}`,
		"list_skills":                 `{"skills":[{"name":"guide","description":"Space guide","path":"/skills/guide/SKILL.md"}]}`,
		"read_skill":                  `{"path":"SKILL.md","content":"# Guide","size":7}`,
		"tool_search":                 `{"tools":[{"name":"mcp__gh__search","description":"Search"}],"total":1}`,
	}

	all := builtinToolDefinitions(Agent{EnableMemory: true}, true, true, defaultPlatformWebToolDefaults())
	for _, group := range []struct {
		label string
		tools []agentTool
	}{
		{"full", all},
		{"bot", scopedBotCatalog(agentCatalog{Tools: all}, botOrigin{BotMode: true, Platform: "zakurabot"}).Tools},
		{"sandbox", sandboxAgentCatalog().Tools},
	} {
		for _, tool := range group.tools {
			label := group.label + "/" + tool.Name
			if strings.TrimSpace(tool.Description) == "" {
				t.Errorf("%s: missing tool description", label)
			}
			if _, err := compileToolSchema(label+":input", tool.InputSchema); err != nil {
				t.Errorf("%s input schema failed compilation: %v", label, err)
			}
			assertCompleteSchemaTree(t, label, "input", tool.InputSchema)

			if noStructuredObjectOutput[tool.Name] {
				if tool.OutputSchema != nil {
					t.Errorf("%s: expected nil OutputSchema for non-object output tool", label)
				}
				continue
			}
			if tool.OutputSchema == nil {
				t.Errorf("%s: missing OutputSchema", label)
				continue
			}
			if tool.OutputSchema["type"] != "object" {
				t.Errorf("%s: OutputSchema top-level type must be object, got %#v", label, tool.OutputSchema["type"])
			}
			if _, err := compileToolSchema(label+":output", tool.OutputSchema); err != nil {
				t.Errorf("%s output schema failed compilation: %v", label, err)
			}
			assertCompleteSchemaTree(t, label, "output", tool.OutputSchema)
			sample, ok := samples[tool.Name]
			if !ok {
				t.Errorf("%s: missing output conformance sample", label)
				continue
			}
			if err := validateToolOutput(tool, json.RawMessage(sample)); err != nil {
				t.Errorf("%s sample failed OutputSchema validation: %v", label, err)
			}
		}
	}
}

func TestNestedToolPreflightBeforeApproval(t *testing.T) {
	for _, wrapper := range []bool{false, true} {
		t.Run(fmt.Sprint(wrapper), func(t *testing.T) {
			s, a, session, run := approvalFixture(t, map[string]any{"policy": "always_ask"})
			h := &handler{deps: s.store.deps, store: s.store, service: s}
			if err := h.deps.Gorm.Table("agents").Where("id=?", a.ID).Update("enable_memory", true).Error; err != nil {
				t.Fatal(err)
			}
			ctx := context.WithValue(context.Background(), computerRunKey{}, run.ID)
			var err error
			if wrapper {
				_, err = h.runToolExecute(ctx, "tenant", a.ID, session.ID, "outer", json.RawMessage(`{"name":"memory_remember","arguments":{}}`))
			} else {
				_, err = h.runCodemodeCall(ctx, "tenant", a.ID, session.ID, "outer/codemode-1", "memory_remember", json.RawMessage(`{}`))
			}
			if err == nil || !strings.Contains(err.Error(), "content") {
				t.Fatalf("missing schema error: %v", err)
			}
			var approvals int64
			h.deps.Gorm.Table("agent_tool_approvals").Where("session_id=?", session.ID).Count(&approvals)
			if approvals != 0 {
				t.Fatal("invalid nested call requested approval")
			}
		})
	}
}

func TestToolPreflightBeforeApprovalAndHooks(t *testing.T) {
	for _, input := range []string{`{}`, `{"content":1}`, `null`, `[]`, `{"content":`} {
		t.Run(input, func(t *testing.T) {
			s, a, session, run := approvalFixture(t, map[string]any{"policy": "always_ask"})
			var effects atomic.Int32
			s.toolRunner = func(context.Context, string, string, string, string, string, json.RawMessage) (json.RawMessage, error) {
				effects.Add(1)
				return json.RawMessage(`{}`), nil
			}
			project := &agentProjectContext{hooks: []projectHookPackage{{Events: map[string][]projectHookGroup{"PreToolUse": {{Actions: []projectHookAction{{Type: "command", Command: "fixture"}}}}}}}, exec: func(context.Context, projectHookPackage, projectHookAction, projectHookInput) (string, error) {
				effects.Add(1)
				return "", nil
			}}
			ctx := context.WithValue(context.Background(), agentProjectContextKey{}, project)
			catalog := agentCatalog{Tools: []agentTool{directBuiltin("memory_remember", "", map[string]any{"content": map[string]any{"type": "string"}}, "content")}}
			messages := []chatMessage{}
			if err := s.runRoundTools(ctx, TurnRequest{Tenant: "tenant", Agent: a.ID, Session: session.ID}, session, run.ID, []modelToolCall{{ID: "call", Name: "memory_remember", Arguments: input}}, catalog, true, 8000, &messages); err != nil {
				t.Fatal(err)
			}
			var approvals int64
			s.store.deps.Gorm.Table("agent_tool_approvals").Where("session_id=?", session.ID).Count(&approvals)
			if effects.Load() != 0 || approvals != 0 || len(messages) != 1 || !strings.Contains(messages[0].Content, "arguments") {
				t.Fatalf("effects=%d approvals=%d messages=%+v", effects.Load(), approvals, messages)
			}
		})
	}
}
