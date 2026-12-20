// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"time"
)

type agentTool struct {
	Name              string
	Kind              string
	InstanceID        string
	LocalName         string
	Description       string
	InputSchema       map[string]any
	Exposure          string
	Parallel          bool
	ServerName        string
	ServerRef         string
	ServerDescription string
}

type agentCatalog struct {
	Tools  []agentTool
	Loaded []string
}

const TOOL_SEARCH_DESCRIPTION = "Discover upstream MCP tools by keywords or server. Zakura native tools are already listed and can be called directly. Omit query to browse upstream tools; names can inspect any available tool's schema. Set includeSchemas:true (or names:[...]) to inspect parameters before calling tool_execute({name, arguments}) or tools[name](arguments) in codemode. Discovery keeps the declared tool list compact; it does not add tools to later turns."

func toolExecuteDefinition() agentTool {
	return directBuiltin("tool_execute", "Call a discovered tool by its exact name and argument object. Use tool_search to inspect its schema first. Returns the tool's original result. Permissions and approval apply to the selected tool. Cannot call tool_execute or codemode recursively.", map[string]any{
		"name":      map[string]any{"type": "string", "description": "Exact name from tool_search."},
		"arguments": map[string]any{"type": "object", "description": "Arguments matching the selected tool's input schema."},
	}, "name", "arguments")
}

func sanitizeToolName(v string) string {
	var b strings.Builder
	for _, r := range v {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func mcpToolModelName(ref, instanceName, local string) string {
	slug := slugify(ref)
	if slug == "" {
		slug = slugify(instanceName)
	}
	name := "mcp__" + slug + "__" + sanitizeToolName(local)
	if len(name) > 64 {
		sum := sha256.Sum256([]byte(slug + "\x00" + local))
		name = name[:55] + hex.EncodeToString(sum[:])[:8]
	}
	return name
}

func mcpExposureValue(value string) bool {
	switch value {
	case "direct", "deferred", "hidden":
		return true
	}
	return false
}

func mcpToolPatternRegExp(pattern string) string {
	var b strings.Builder
	b.WriteString("^")
	for _, r := range pattern {
		switch r {
		case '*':
			b.WriteString(".*")
		case '.', '+', '?', '^', '$', '{', '}', '(', ')', '|', '[', ']', '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteString("$")
	return b.String()
}

func toolExposureOf(config map[string]any, localToolName string) string {
	exposure := "deferred"
	if value, ok := config["exposure"].(string); ok && mcpExposureValue(value) {
		exposure = value
	}
	overrides, _ := config["toolExposure"].(map[string]any)
	if len(overrides) == 0 {
		return exposure
	}
	if value, ok := overrides[localToolName].(string); ok && mcpExposureValue(value) {
		return value
	}
	patterns := make([]string, 0, len(overrides))
	for pattern := range overrides {
		if strings.Contains(pattern, "*") {
			patterns = append(patterns, pattern)
		}
	}
	sort.Strings(patterns)
	for _, pattern := range patterns {
		value, ok := overrides[pattern].(string)
		if !ok || !mcpExposureValue(value) {
			continue
		}
		if regexp.MustCompile(mcpToolPatternRegExp(pattern)).MatchString(localToolName) {
			return value
		}
	}
	return exposure
}

func directBuiltin(name, description string, properties map[string]any, required ...string) agentTool {
	if properties == nil {
		properties = map[string]any{}
	}
	schema := map[string]any{"type": "object", "properties": properties}
	if len(required) > 0 {
		schema["required"] = required
	}
	return agentTool{Name: name, Kind: "builtin", LocalName: name, Description: description, InputSchema: schema, Exposure: "direct", Parallel: name == "fs_read" || name == "fs_list"}
}

func normalizeToolSchema(schema map[string]any) map[string]any {
	if schema == nil {
		schema = map[string]any{}
	}
	if _, ok := schema["type"]; !ok {
		schema["type"] = "object"
	}
	if _, ok := schema["properties"]; !ok {
		schema["properties"] = map[string]any{}
	}
	return schema
}

func (h *handler) workspaceAvailable(ctx context.Context, tenant, agentID string) bool {
	var rec struct {
		EnableComputer bool `gorm:"column:enable_computer"`
	}
	err := h.deps.Gorm.WithContext(ctx).Table("agents AS a").
		Select("s.enable_computer AS enable_computer").
		Joins("JOIN spaces s ON s.id=a.space_id").
		Joins("JOIN runtime_nodes n ON n.id=s.runtime_node_id").
		Where("a.tenant_id=? AND a.id=? AND n.status IN ('online','draining')", tenant, agentID).
		Take(&rec).Error
	if err != nil {
		return false
	}
	return rec.EnableComputer
}

func (h *handler) agentMCPInstances(ctx context.Context, tenant, agentID, spaceID string) []mcpInstance {
	type row struct {
		ID   string `gorm:"column:id"`
		Name string `gorm:"column:name"`
		Ref  string `gorm:"column:component_ref"`
	}
	policies, policyErr := h.effectiveMCPPolicies(ctx, tenant, agentID, spaceID)
	if policyErr != nil {
		return []mcpInstance{}
	}
	spaceOverrides, _ := h.loadScopedPluginOverrides(ctx, tenant, "mcp", "space", spaceID)
	var agentOverrides map[string]bool
	if agentID != "" {
		agentOverrides, _ = h.loadScopedPluginOverrides(ctx, tenant, "mcp", "agent", agentID)
	}
	seen := map[string]bool{}
	out := []mcpInstance{}
	add := func(id string, isAgentOwned bool) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		if isMCPDisabledByOverrides(spaceOverrides, agentOverrides, id, isAgentOwned) || !policies.instanceAllowed(id) {
			return
		}
		if inst, err := h.getMCPInstance(ctx, tenant, id); err == nil {
			if _, stdio := stdioBodyFromConfig(inst.Config); stdio {
				owner, e := h.mcpOwnerSpace(ctx, inst)
				if e != nil || owner != spaceID {
					return
				}
			}
			out = append(out, inst)
		}
	}
	var spaceRows []row
	if spaceID != "" {
		_ = h.deps.Gorm.WithContext(ctx).Raw(`SELECT DISTINCT i.id AS id,i.name AS name,i.component_ref AS component_ref FROM component_instances i JOIN agent_bindings b ON b.instance_id=i.id AND b.tenant_id=i.tenant_id WHERE i.tenant_id=? AND (i.agent_id IS NULL OR i.agent_id='') AND (i.owner_agent_id IS NULL OR i.owner_agent_id='') AND b.space_id=? AND b.agent_id IS NULL AND i.component_type='mcp' AND i.status IN ('ready','running') ORDER BY i.name,i.id`, tenant, spaceID).Scan(&spaceRows).Error
	}
	for _, item := range spaceRows {
		add(item.ID, false)
	}
	if agentID != "" {
		var agentRows []row
		_ = h.deps.Gorm.WithContext(ctx).Raw(`SELECT DISTINCT id,name,component_ref FROM component_instances WHERE tenant_id=? AND (owner_agent_id=? OR agent_id=?) AND component_type='mcp' AND status IN ('ready','running') ORDER BY name,id`, tenant, agentID, agentID).Scan(&agentRows).Error
		for _, item := range agentRows {
			add(item.ID, true)
		}
	}
	return out
}

func (h *handler) agentMCPCatalogTools(ctx context.Context, tenant, agentID, spaceID string) []agentTool {
	instances := h.agentMCPInstances(ctx, tenant, agentID, spaceID)
	policies, err := h.effectiveMCPPolicies(ctx, tenant, agentID, spaceID)
	if err != nil {
		return []agentTool{}
	}
	out := []agentTool{}
	for _, inst := range instances {
		if !policies.instanceAllowed(inst.ID) {
			continue
		}
		cfg := map[string]any{}
		_ = json.Unmarshal(inst.Config, &cfg)
		serverDescription, _ := cfg["description"].(string)
		if serverDescription == "" {
			serverDescription = inst.Name
		}
		listed, err := h.listMCPToolDefinitions(ctx, inst)
		if err != nil {
			continue
		}
		for _, tool := range listed {
			local, _ := tool["name"].(string)
			description, _ := tool["description"].(string)
			schema, _ := tool["inputSchema"].(map[string]any)
			if local == "" {
				continue
			}
			if !policies.operationAllowed(inst, "tools/call", local) {
				continue
			}
			out = append(out, agentTool{
				Name:              mcpToolModelName(inst.Ref, inst.Name, local),
				Kind:              "mcp",
				InstanceID:        inst.ID,
				LocalName:         local,
				Description:       description,
				InputSchema:       normalizeToolSchema(schema),
				Exposure:          toolExposureOf(cfg, local),
				ServerName:        inst.Name,
				ServerRef:         inst.Ref,
				ServerDescription: serverDescription,
			})
		}
	}
	return out
}

func (h *handler) agentToolCatalog(ctx context.Context, tenant, agentID string) (catalog agentCatalog, err error) {
	sandbox, policyErr := h.agentSandboxRequired(ctx, tenant, agentID)
	if policyErr != nil {
		return agentCatalog{}, policyErr
	}
	if sandbox {
		return sandboxAgentCatalog(), nil
	}
	agent, err := h.store.GetAgent(ctx, tenant, agentID)
	if err != nil {
		return agentCatalog{}, err
	}
	agent.EnableMemory = effectiveAgentMemoryEnabled(ctx, h.store, tenant, agent)
	webDefaults, err := h.spaceWebToolDefaults(ctx, tenant, agent.SpaceID)
	if err != nil {
		return agentCatalog{}, err
	}
	mcpTools := h.agentMCPCatalogTools(ctx, tenant, agentID, agent.SpaceID)
	hasSearchableMCP := false
	for _, tool := range mcpTools {
		if tool.Exposure != "hidden" {
			hasSearchableMCP = true
			break
		}
	}
	tools := builtinToolDefinitions(agent, h.workspaceAvailable(ctx, tenant, agentID), hasSearchableMCP, webDefaults)
	tools = append(tools, mcpTools...)
	return agentCatalog{Tools: tools}, nil
}

// Native definitions are shared with the downstream Space MCP surface. Only
// external MCP tools participate in deferred exposure.
func builtinToolDefinitions(agent Agent, workspace, hasSearchableMCP bool, platformWebDefaults platformWebToolDefaults) []agentTool {
	tools := []agentTool{directBuiltin("list_computers", "List this chat's Space computers and the immutable default selected for this run. No credentials are returned and no computer is provisioned. Use computerId on supported workspace tools to override this run default for that call only; overrides never change defaults.", map[string]any{})}
	if agent.EnableMemory {
		tools = append(tools,
			directBuiltin("memory_search", "Search long-term memory across 1-on-1 DMs, group chats and past sessions using hybrid semantic, keyword and associative graph recall.", map[string]any{
				"query":    map[string]any{"type": "string", "description": "Search query (topics, user preferences, people, or past events)."},
				"layer":    map[string]any{"type": "string", "enum": []string{"fact", "preference", "episode", "social", "core", "note"}, "description": "Optional memory layer filter."},
				"scope":    map[string]any{"type": "string", "enum": []string{"all", "dm", "group", "chat", "global"}, "description": "Optional channel scope filter. Default recalls across all permitted scopes."},
				"group_id": map[string]any{"type": "string", "description": "Optional group chat ID to focus recall on a specific group."},
				"limit":    map[string]any{"type": "integer", "description": "Max results. Default 8."},
			}, "query"),
			directBuiltin("memory_remember", "Store or consolidate a durable memory (user preference, fact, episodic milestone or social dynamic) for recall across DMs and group chats.", map[string]any{
				"content":    map[string]any{"type": "string", "description": "Self-contained memory statement."},
				"title":      map[string]any{"type": "string", "description": "Short topic title."},
				"layer":      map[string]any{"type": "string", "enum": []string{"note", "fact", "preference", "episode", "social", "core"}, "description": "Memory cognitive layer. Default note."},
				"importance": map[string]any{"type": "string", "enum": []string{"1", "2", "3", "4", "5"}, "description": "Importance 1–5. Default 3."},
				"pinned":     map[string]any{"type": "boolean", "description": "Pin high-priority core context so it is always recalled."},
				"tags":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional keywords."},
			}, "content"),
		)
	}
	if workspace {
		tools = append(tools,
			directBuiltin("fs_list", "List files in a workspace directory.", map[string]any{
				"path": map[string]any{"type": "string", "description": `Directory path under /workspace. Default ".".`},
			}),
			directBuiltin("fs_read", "Read a text file from the workspace.", map[string]any{
				"path":   map[string]any{"type": "string"},
				"offset": map[string]any{"type": "integer", "description": "Line offset, 0-based."},
				"limit":  map[string]any{"type": "integer", "description": "Max bytes to read. Default 65536."},
			}, "path"),
			directBuiltin("fs_write", "Write a text file in the workspace.", map[string]any{
				"path":    map[string]any{"type": "string"},
				"content": map[string]any{"type": "string"},
			}, "path", "content"),
			directBuiltin("shell_exec", "Run a shell command. Legacy host mode uses the configured host or workspace container without the restricted sandbox policy. Sandbox mode uses a restricted per-command container with a read-only workspace and no network, and requires a configured runner.", map[string]any{
				"command":        map[string]any{"type": "string", "description": "Shell command to run in the workspace."},
				"execution_mode": map[string]any{"type": "string", "enum": []string{"host", "sandbox"}, "description": "sandbox selects restricted per-command execution. host preserves existing workspace execution: bare host or workspace container according to workspace configuration. The response identifies the actual transport and whether the restricted policy applied. Runner enforcement cannot be disabled by this setting."},
				"timeout_ms":     map[string]any{"type": "integer", "description": "Deadline in ms. Default 60000, max 300000."},
			}, "command"),
			directBuiltin("codemode", "Compose tool calls in a JavaScript async function body inside the workspace (not a restricted JS sandbox). Use await searchTools(query, {limit, server, includeSchemas}) to discover tools and await describeTool(name) to inspect parameters. Call await tools[name](args), including deferred tools, without loading schemas into later turns. Promise.all/allSettled runs independent calls with up to 4 workers; await every call. text(value), console.log and return emit output (24 KB cap); intermediate results stay in the script. MCP results preserve isError/structuredContent. At most 128 calls including discovery; tool permissions and approvals still apply. Nested codemode/tool_execute is not allowed.", map[string]any{
				"code":       map[string]any{"type": "string", "description": "JavaScript source."},
				"timeout_ms": map[string]any{"type": "integer", "description": "Deadline in ms. Default 120000, max 600000."},
			}, "code"),
			directBuiltin("apply_patch", "Apply a unified diff patch to the workspace.", map[string]any{
				"patch": map[string]any{"type": "string", "description": "Unified diff (git style)."},
			}, "patch"),
			directBuiltin("computer_screenshot", "Take a screenshot of the workspace desktop.", map[string]any{}),
			directBuiltin("computer_click", "Click on the workspace desktop at pixel coordinates.", map[string]any{
				"x":          map[string]any{"type": "integer", "description": "Pixel x coordinate."},
				"y":          map[string]any{"type": "integer", "description": "Pixel y coordinate."},
				"button":     map[string]any{"type": "string", "enum": []any{"left", "right", "middle"}, "description": "Mouse button. Default left."},
				"count":      map[string]any{"type": "integer", "description": "Click count 1-3. Default 1. Use 2 for a double-click."},
				"move_first": map[string]any{"type": "boolean", "description": "Move the pointer before clicking. Default true."},
			}, "x", "y"),
			directBuiltin("computer_type", "Type text into the focused window on the workspace desktop.", map[string]any{
				"text":     map[string]any{"type": "string", "description": "Text to type."},
				"delay_ms": map[string]any{"type": "integer", "description": "Delay between keystrokes in ms. Default 25, max 200."},
			}, "text"),
			directBuiltin("computer_key", "Press a key or key combination (e.g. Return, ctrl+c) on the workspace desktop.", map[string]any{
				"key": map[string]any{"type": "string", "description": "Key or combination, e.g. Return or ctrl+c."},
			}, "key"),
			directBuiltin("desktop_info", "Inspect the workspace desktop: screen geometry, focused window and uptime.", map[string]any{}),
			directBuiltin("browser_open", "Open a URL in the workspace browser (Chromium via CDP) and return the page title and visible text.", map[string]any{
				"url": map[string]any{"type": "string", "description": "http(s) URL to open."},
			}, "url"),
			directBuiltin("browser_click", "Click an element in the workspace browser by CSS selector.", map[string]any{
				"selector":   map[string]any{"type": "string", "description": "CSS selector of the element to click."},
				"timeout_ms": map[string]any{"type": "integer", "description": "Deadline in ms waiting for the element. Default 5000."},
			}, "selector"),
			directBuiltin("browser_type", "Type text into an element (or the focused element) in the workspace browser; optionally submit.", map[string]any{
				"selector": map[string]any{"type": "string", "description": "CSS selector of the target element. Defaults to the focused element."},
				"text":     map[string]any{"type": "string", "description": "Text to type."},
				"submit":   map[string]any{"type": "boolean", "description": "Submit the surrounding form after typing."},
			}, "text"),
		)
	}
	if platformWebDefaults.webSearchEnabled {
		tools = append(tools, directBuiltin("web_search", "Search the web for current information. Returns ranked results with titles, URLs and text snippets.", map[string]any{
			"query": map[string]any{"type": "string", "description": "Search query."},
			"limit": map[string]any{"type": "integer", "description": "Max results 1-10. Default 5."},
		}, "query"))
	}
	if platformWebDefaults.webFetchEnabled {
		tools = append(tools, directBuiltin("web_fetch", "Fetch a web page and return its text content.", map[string]any{
			"url":       map[string]any{"type": "string", "description": "The http(s) URL to fetch."},
			"max_bytes": map[string]any{"type": "integer", "description": "Max content bytes. Default 20000, max 100000."},
		}, "url"))
	}
	tools = append(tools,
		directBuiltin("chat_read_file", "Read an uploaded file in this bot conversation by fileId. Continue at nextOffset for large files.", map[string]any{
			"fileId": map[string]any{"type": "string"},
			"offset": map[string]any{"type": "integer", "minimum": 0},
		}, "fileId"),
		directBuiltin("chat_reply", "Deliver a chat message bubble and/or files under your own identity. In group chats, if new messages arrived while you were drafting, chat_reply notifies you before sending so you can adapt or skip; pass acknowledgeLatest:true after incorporating them.", map[string]any{
			"text":              map[string]any{"type": "string", "description": "Conversational message text. Bot bubbles render ONLY **bold** and [label](url) links — do not use other Markdown syntax (no # headings, code fences, backticks, tables, or blockquotes)."},
			"replyToMessageId":  map[string]any{"type": "string", "description": "Leave empty for normal replies to recent messages! ONLY set when replying to an old message buried several turns earlier to avoid ambiguity."},
			"acknowledgeLatest": map[string]any{"type": "boolean", "description": "Set true when resending after reviewing newly arrived group messages."},
			"attachments": map[string]any{
				"type": "array", "maxItems": 10,
				"items": map[string]any{"type": "object", "properties": map[string]any{
					"fileId": map[string]any{"type": "string"},
					"name":   map[string]any{"type": "string"},
					"text":   map[string]any{"type": "string"},
					"base64": map[string]any{"type": "string"},
				}},
			},
		}),
		directBuiltin("chat_react", "Add an emoji reaction (e.g. 👍, ❤️, 😂, 🎉, 👀) to a message in this Bot DM or Group Chat without sending a text bubble.", map[string]any{
			"messageId": map[string]any{"type": "string", "description": "Target messageId to react to."},
			"emoji":     map[string]any{"type": "string", "description": "Single emoji (1–16 chars)."},
		}, "messageId", "emoji"),
		directBuiltin("chat_skip", "Conclude your group chat turn silently without posting a message (e.g. when another member already answered or no reply is needed).", map[string]any{
			"reason": map[string]any{"type": "string", "description": "Brief internal reason for staying silent."},
		}),
		directBuiltin("chat_group_send", "Post a message under your own identity into a Space Group Chat that you belong to (e.g. when a user in 1-on-1 DM asks you to sync, announce, or @mention a teammate in a shared group).", map[string]any{
			"groupId":          map[string]any{"type": "string", "description": "Target groupId (grp_...) of a group chat you belong to. Optional if groupName is provided."},
			"groupName":        map[string]any{"type": "string", "description": "Target group chat name in your Space. Optional if groupId is provided."},
			"text":             map[string]any{"type": "string", "description": "Message text to post in the group chat (can include @MemberName mentions; supports ONLY **bold** and [label](url) links, no other Markdown)."},
			"replyToMessageId": map[string]any{"type": "string", "description": "Optional messageId in that group chat to quote/reply to."},
		}, "text"),
		directBuiltin("chat_dm", "Deliver a private 1-on-1 Direct Message to the user's private Bot DM thread with you (e.g. when in a Group Chat and asked to DM detailed/sensitive info privately without spamming the group).", map[string]any{
			"text":   map[string]any{"type": "string", "description": "Private 1-on-1 message text to send to the user's DM with you (supports ONLY **bold** and [label](url) links, no other Markdown)."},
			"userId": map[string]any{"type": "string", "description": "Optional target userId in this group; defaults to the active human speaker."},
		}, "text"),
		directBuiltin("bot_talk", "Send a private bot-to-bot message to another Bot in the same Space for private discussion, opinion alignment, or long-term collaboration (recorded in your persistent bilateral peer thread, invisible to users unless summarized). By default wait:true waits for and returns the peer bot's private reply directly so you NEVER need sleep/polling; set wait:false for async background messaging, or conclude:true for a final FYI wrap-up note.", map[string]any{
			"target":         map[string]any{"type": "string", "description": "Target peer Bot ID, name, or slug in this Space (e.g. '新 Agent')."},
			"message":        map[string]any{"type": "string", "description": "Private message content to send to the peer Bot."},
			"wait":           map[string]any{"type": "boolean", "description": "Wait synchronously for the peer Bot's private reply and return it directly (default true from Group/DM/Chat/Routine turns; forced false inside peer inbox turns)."},
			"conclude":       map[string]any{"type": "boolean", "description": "Set true when sending a final wrap-up/FYI note that does not require another reply bounce from the peer."},
			"timeoutSeconds": map[string]any{"type": "integer", "description": "Optional wait deadline in seconds when wait:true (default 120, max 240)."},
		}, "target", "message"),
		directBuiltin("ask_user", "Ask the user a question and wait for their reply. Use when a decision, confirmation, or missing information blocks progress.", map[string]any{
			"question": map[string]any{"type": "string", "description": "The question to ask the user."},
			"title":    map[string]any{"type": "string", "description": "Optional short title for the question."},
			"options": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":          map[string]any{"type": "string"},
						"label":       map[string]any{"type": "string"},
						"description": map[string]any{"type": "string"},
					},
					"required": []any{"id", "label"},
				},
			},
			"allowMultiple":    map[string]any{"type": "boolean"},
			"secret":           map[string]any{"type": "boolean"},
			"mode":             map[string]any{"type": "string", "enum": []any{"sync", "async"}},
			"timeoutSeconds":   map[string]any{"type": "integer", "description": "Deadline in seconds. Default 600."},
			"defaultOptionIds": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"placeholder":      map[string]any{"type": "string"},
		}, "question"),
	)
	tools = append(tools,
		directBuiltin("list_sessions", "List recent sessions for this agent.", map[string]any{
			"limit": map[string]any{"type": "integer", "description": "Max sessions. Default 20."},
			"kind":  map[string]any{"type": "string", "description": "Filter by session kind."},
		}),
		directBuiltin("search_sessions", "Search owned history across DMs, group chats and sessions for messages, tool calls, file paths, failures and summaries. Returns snippets and sequence numbers.", map[string]any{
			"source":     map[string]any{"type": "string", "enum": []string{"agent", "group", "gateway"}, "description": "Default agent (1-on-1 DMs & chat sessions). Use group to search group chats you belong to, or gateway for recorded AI Gateway conversations in your Space."},
			"query":      map[string]any{"type": "string", "description": "Text or file path; optional for error or delegation history."},
			"kind":       map[string]any{"type": "string", "enum": []string{"all", "message", "tool", "error", "summary", "delegate"}},
			"session_id": map[string]any{"type": "string", "description": "Return matching records from this session or group ID."},
			"limit":      map[string]any{"type": "integer", "description": "Max results. Default 20."},
		}),
		directBuiltin("get_messages", "Read recent messages from a 1-on-1 session, peer bot thread, group chat, or gateway conversation.", map[string]any{
			"source":     map[string]any{"type": "string", "enum": []string{"agent", "group", "gateway"}, "description": "Default agent. Use group to read a group chat transcript (pass groupId as session_id, or omit session_id when currently in a group turn), or gateway for recorded AI Gateway conversations."},
			"peer_agent": map[string]any{"type": "string", "description": "Optional peer Bot ID, name, or slug in your Space to directly read your persistent private bot-to-bot conversation history with that peer."},
			"around_seq": map[string]any{"type": "integer", "minimum": 1, "description": "Read transcript evidence near a sequence number returned by search_sessions. Includes tool activity, errors and summaries in an events array."},
			"query":      map[string]any{"type": "string", "description": "Optional literal text to find in older messages. Results include sequence numbers for reference."},
			"session_id": map[string]any{"type": "string", "description": "Session id or group id. Defaults to the current session."},
			"limit":      map[string]any{"type": "integer", "description": "Max messages. Default 200."},
		}),
		directBuiltin("import_session", "Create a session from a list of chat messages.", map[string]any{
			"title": map[string]any{"type": "string", "description": "Session title. Default \"Imported session\"."},
			"messages": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"role":    map[string]any{"type": "string", "enum": []any{"user", "assistant"}},
						"content": map[string]any{"type": "string"},
					},
					"required": []any{"role", "content"},
				},
			},
		}, "messages"),
		directBuiltin("list_routines", "List automation routines for this agent.", map[string]any{}),
		directBuiltin("create_routine", "Create a cron automation routine.", map[string]any{
			"name":               map[string]any{"type": "string"},
			"prompt":             map[string]any{"type": "string"},
			"schedule":           map[string]any{"type": "string", "description": "Cron expression, e.g. \"0 * * * *\" or @hourly."},
			"bypassToolApproval": map[string]any{"type": "boolean", "description": "Only when explicitly requested by the user: bypass always-ask approvals during this routine. Deny and explicit ask rules still apply. Default false."},
		}, "name", "prompt", "schedule"),
		directBuiltin("update_routine", "Update a routine's name, prompt, schedule or enabled state.", map[string]any{
			"bypassToolApproval": map[string]any{"type": "boolean", "description": "Change approval bypass only when explicitly requested by the user."},
			"id":                 map[string]any{"type": "string"},
			"name":               map[string]any{"type": "string"},
			"prompt":             map[string]any{"type": "string"},
			"schedule":           map[string]any{"type": "string"},
			"enabled":            map[string]any{"type": "boolean"},
		}, "id"),
		directBuiltin("pause_routine", "Pause a routine.", map[string]any{
			"id": map[string]any{"type": "string"},
		}, "id"),
		directBuiltin("delete_routine", "Delete a routine.", map[string]any{
			"id": map[string]any{"type": "string"},
		}, "id"),
		directBuiltin("run_routine", "Run a routine now.", map[string]any{
			"id": map[string]any{"type": "string"},
		}, "id"),
		directBuiltin("list_automation_runs", "List recent automation runs.", map[string]any{
			"limit": map[string]any{"type": "integer", "description": "Max runs. Default 20."},
		}),
		directBuiltin("space_bots", "Manage bots and decentralized group chats in the current Space. Use action='list' to list all bots (kind='bot') and groups (kind='group'); action='create' to create a bot; action='group' to create a new decentralized group chat (requires name and members); action='rename' to rename a bot or group; or action='send' to send a private message to a peer bot (prefer bot_talk for synchronous/multi-round private discussion).", map[string]any{
			"action":         map[string]any{"type": "string", "enum": []string{"list", "create", "rename", "send", "group"}, "description": "Operation: 'list' lists bots and groups in this Space; 'create' creates a new bot (requires name); 'group' creates a new group chat (requires name and members, does NOT list groups); 'rename' renames a bot or group (requires target and name); 'send' messages a peer bot (requires target and message)."},
			"target":         map[string]any{"type": "string", "description": "For send or rename: target bot/group ID or name."},
			"name":           map[string]any{"type": "string", "description": "Required for create, group, and rename (1–100 chars): display name for the bot or group chat. When creating a group and the user gave no name, choose a concise descriptive name."},
			"message":        map[string]any{"type": "string", "description": "Required for send: private message text to deliver to target peer bot."},
			"wait":           map[string]any{"type": "boolean", "description": "For send: wait synchronously for the peer bot's reply."},
			"conclude":       map[string]any{"type": "boolean", "description": "For send: mark as final wrap-up FYI note."},
			"timeoutSeconds": map[string]any{"type": "integer", "description": "For send when wait:true: wait deadline in seconds."},
			"instructions":   map[string]any{"type": "string", "description": "For create or group: optional role/objective/topic description. A new bot cannot see your conversation; use send or bot_talk for an immediate task."},
			"members":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Required for group: 2–8 distinct bot IDs (kind='bot' only, never group IDs) in this Space; include your own bot ID when you should also be a member."},
		}, "action"),
		directBuiltin("delegate_agent", "Delegate a task to another agent and wait for its result.", map[string]any{
			"agent":  map[string]any{"type": "string", "description": "Target agent id, slug or name."},
			"prompt": map[string]any{"type": "string"},
		}, "agent", "prompt"),
	)
	if hasSearchableMCP {
		tools = append(tools,
			directBuiltin("list_mcp_resources", "List resources provided by MCP servers. Resources share data such as files, database schemas or application-specific information. Prefer resources over web search when possible.", map[string]any{
				"server": map[string]any{"type": "string", "description": "MCP server name, component ref or mcp__ slug. Omit to list every server with resources."},
				"cursor": map[string]any{"type": "string", "description": "Opaque cursor from a previous call with the same server; omit for the first page."},
			}),
			directBuiltin("list_mcp_resource_templates", "List resource templates provided by MCP servers. Parameterized templates share data that takes parameters.", map[string]any{
				"server": map[string]any{"type": "string", "description": "MCP server name, component ref or mcp__ slug. Omit to list every server with resources."},
			}),
			directBuiltin("read_mcp_resource", "Read a specific resource from an MCP server given the server name and resource URI.", map[string]any{
				"server": map[string]any{"type": "string", "description": "MCP server name exactly as configured. Must match the 'server' field returned by list_mcp_resources."},
				"uri":    map[string]any{"type": "string", "description": "Resource URI to read. Must be one of the URIs returned by list_mcp_resources."},
			}, "server", "uri"),
		)
	}
	// Only built-in workspace tools own this argument. Do not modify external
	// MCP schemas: a server may already define computerId with other semantics.
	for i := range tools {
		if computerBoundTool(tools[i].Name) {
			props, ok := tools[i].InputSchema["properties"].(map[string]any)
			if ok {
				props["computerId"] = map[string]any{"type": "string", "minLength": 1, "description": "Computer ID returned by list_computers. Omit to use the immutable run default. Does not change chat or Space defaults. Unconnected computers fail rather than fall back."}
			}
		}
	}
	tools = append(tools, skillToolDefinitions()...)
	tools = append(tools, directBuiltin("tool_search", TOOL_SEARCH_DESCRIPTION, toolDiscoveryProperties()), toolExecuteDefinition())
	return tools
}

type cachedCatalog struct {
	catalog agentCatalog
	at      time.Time
}

func (h *handler) cachedAgentToolCatalog(ctx context.Context, tenant, agentID string) (agentCatalog, error) {
	sandbox, policyErr := h.agentSandboxRequired(ctx, tenant, agentID)
	if policyErr != nil {
		return agentCatalog{}, policyErr
	}
	if sandbox {
		return sandboxAgentCatalog(), nil
	}
	key := tenant + "/" + agentID
	h.agentToolMu.Lock()
	if h.agentToolCache != nil {
		if entry, ok := h.agentToolCache[key]; ok && h.store.now().Sub(entry.at) < 30*time.Second {
			catalog := entry.catalog
			h.agentToolMu.Unlock()
			return catalog, nil
		}
	}
	h.agentToolMu.Unlock()
	redisKey := "zakura:agenttools:" + tenant + ":" + agentID
	if h.deps.Redis != nil && h.deps.Redis.Enabled() {
		if raw, ok := h.deps.Redis.Get(ctx, redisKey); ok {
			var catalog agentCatalog
			if json.Unmarshal(raw, &catalog) == nil {
				h.storeCatalogCache(key, catalog)
				return catalog, nil
			}
		}
	}
	catalog, err := h.agentToolCatalog(ctx, tenant, agentID)
	if err != nil {
		return agentCatalog{}, err
	}
	if h.deps.Redis != nil && h.deps.Redis.Enabled() {
		if raw, err := json.Marshal(catalog); err == nil {
			h.deps.Redis.Set(ctx, redisKey, raw, 30*time.Second)
		}
	}
	h.storeCatalogCache(key, catalog)
	return catalog, nil
}

func (h *handler) invalidateTenantToolCatalogs(ctx context.Context, tenant string) {
	h.agentToolMu.Lock()
	for key := range h.agentToolCache {
		if strings.HasPrefix(key, tenant+"/") {
			delete(h.agentToolCache, key)
		}
	}
	h.agentToolMu.Unlock()
	if h.deps.Redis != nil && h.deps.Redis.Enabled() {
		var agents []string
		if h.deps.Gorm.WithContext(ctx).Table("agents").Where("tenant_id=?", tenant).Pluck("id", &agents).Error == nil {
			for _, id := range agents {
				h.deps.Redis.Del(ctx, "zakura:agenttools:"+tenant+":"+id)
			}
		}
	}
}

func (h *handler) storeCatalogCache(key string, catalog agentCatalog) {
	h.agentToolMu.Lock()
	if h.agentToolCache == nil {
		h.agentToolCache = map[string]cachedCatalog{}
	}
	h.agentToolCache[key] = cachedCatalog{catalog: catalog, at: h.store.now()}
	h.agentToolMu.Unlock()
}
