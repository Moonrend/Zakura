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
	Name         string
	Kind         string
	InstanceID   string
	LocalName    string
	Description  string
	InputSchema  map[string]any
	OutputSchema map[string]any
	// Display metadata passed through from upstream MCP tool definitions.
	Title             string
	Annotations       map[string]any
	Icons             []any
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

const TOOL_SEARCH_DESCRIPTION = "Discover upstream MCP tools by keywords or server. Zakura native tools are already listed and can be called directly. Omit query to browse upstream tools; names can inspect any available tool's input and output schema. Set includeSchemas:true (or names:[...]) to inspect parameters and output format before calling tool_execute({name, arguments}) or tools[name](arguments) in codemode. Discovery keeps the declared tool list compact; it does not add tools to later turns."

func toolExecuteDefinition() agentTool {
	return directBuiltin("tool_execute", "Call a discovered tool by its exact name and argument object. Use tool_search to inspect its schema first. Returns the selected tool's original result (JSON object, MCP CallToolResult, or plain text). Permissions and approval apply to the selected tool. Cannot call tool_execute or codemode recursively.", map[string]any{
		"name":      map[string]any{"type": "string", "minLength": 1, "description": "Exact tool name from tool_search."},
		"arguments": map[string]any{"type": "object", "default": map[string]any{}, "description": "Argument object matching the selected tool's inputSchema. Omit or pass {} for tools that take no arguments."},
	}, "name")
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

func objectOutputSchema(properties map[string]any, required ...string) map[string]any {
	if properties == nil {
		properties = map[string]any{}
	}
	schema := map[string]any{"type": "object", "properties": properties}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func directBuiltinWithOutput(name, description string, properties, outputSchema map[string]any, required ...string) agentTool {
	if properties == nil {
		properties = map[string]any{}
	}
	schema := map[string]any{"type": "object", "properties": properties}
	if len(required) > 0 {
		schema["required"] = required
	}
	return agentTool{
		Name:         name,
		Kind:         "builtin",
		LocalName:    name,
		Description:  description,
		InputSchema:  schema,
		OutputSchema: outputSchema,
		Exposure:     "direct",
		Parallel:     name == "fs_read" || name == "fs_list",
	}
}

func directBuiltin(name, description string, properties map[string]any, required ...string) agentTool {
	return directBuiltinWithOutput(name, description, properties, nil, required...)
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

func normalizeOutputSchema(schema map[string]any) map[string]any {
	if len(schema) == 0 {
		return nil
	}
	out := make(map[string]any, len(schema)+1)
	for k, v := range schema {
		out[k] = v
	}
	if _, ok := out["type"]; !ok {
		if _, hasProps := out["properties"]; hasProps {
			out["type"] = "object"
		}
	}
	return out
}

func (h *handler) workspaceAvailable(ctx context.Context, tenant, agentID string) bool {
	var rec struct {
		NodeID     string `gorm:"column:node_id"`
		Generation int64  `gorm:"column:connection_generation"`
	}
	err := h.deps.Gorm.WithContext(ctx).Table("agents AS a").
		Select("n.id AS node_id, n.connection_generation").
		Joins("JOIN spaces s ON s.id=a.space_id AND s.tenant_id=a.tenant_id").
		Joins("JOIN runtime_nodes n ON n.id=s.runtime_node_id AND (n.tenant_id=s.tenant_id OR n.is_shared=TRUE)").
		Where("a.tenant_id=? AND a.id=? AND s.enable_computer=TRUE AND n.kind<>'local'", tenant, agentID).
		Take(&rec).Error
	return err == nil && h.hub.current(rec.NodeID, rec.Generation) != nil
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
			outputSchema, _ := tool["outputSchema"].(map[string]any)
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
				OutputSchema:      normalizeOutputSchema(outputSchema),
				Title:             mcpToolTitle(tool),
				Annotations:       mcpToolAnnotations(tool),
				Icons:             mcpToolIcons(tool),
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

func shellExecOutputSchema() map[string]any {
	return objectOutputSchema(map[string]any{
		"stdout":                  map[string]any{"type": "string", "description": "Captured standard output (truncated if exceeding output budget)."},
		"stderr":                  map[string]any{"type": "string", "description": "Captured standard error (truncated if exceeding output budget)."},
		"exitCode":                map[string]any{"type": []string{"integer", "null"}, "description": "Process exit status code (0 on success), or null if terminated before exit."},
		"executionMode":           map[string]any{"type": []string{"string", "null"}, "description": "Effective execution mode applied (\"host\" or \"sandbox\")."},
		"isolated":                map[string]any{"type": []string{"boolean", "null"}, "description": "Whether execution ran inside an isolated container."},
		"restrictedPolicyApplied": map[string]any{"type": []string{"boolean", "null"}, "description": "Whether the restricted read-only/no-network sandbox policy applied."},
		"timedOut":                map[string]any{"type": []string{"boolean", "null"}, "description": "Whether the command exceeded timeout_ms."},
		"cancelled":               map[string]any{"type": []string{"boolean", "null"}, "description": "Whether execution was cancelled."},
		"truncated":               map[string]any{"type": "boolean", "description": "Whether stdout or stderr was truncated."},
	}, "stdout", "stderr", "exitCode", "truncated")
}

func askUserToolDefinition() agentTool {
	return directBuiltinWithOutput("ask_user", "Ask the user a question and wait for their reply. Use when a decision, confirmation, or missing information blocks progress.", map[string]any{
		"question": map[string]any{"type": "string", "minLength": 1, "description": "The question to ask the user."},
		"title":    map[string]any{"type": "string", "description": "Optional short title displayed above the question."},
		"options": map[string]any{
			"type":        "array",
			"description": "Optional selectable choices presented to the user.",
			"items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":          map[string]any{"type": "string", "minLength": 1, "description": "Stable option identifier returned when selected."},
					"label":       map[string]any{"type": "string", "minLength": 1, "description": "Human-readable option label."},
					"description": map[string]any{"type": "string", "description": "Optional helper text explaining this option."},
				},
				"required": []string{"id", "label"},
			},
		},
		"allowMultiple":    map[string]any{"type": "boolean", "default": false, "description": "Allow selecting multiple options. Default false."},
		"secret":           map[string]any{"type": "boolean", "default": false, "description": "Mask free-text input as a secret or credential. Default false."},
		"mode":             map[string]any{"type": "string", "enum": []string{"sync", "async"}, "default": "sync", "description": "sync waits for the user's reply in this call; async sends the question and returns immediately so the reply arrives as a later message. Default sync."},
		"timeoutSeconds":   map[string]any{"type": "integer", "minimum": 1, "default": 600, "description": "Wait deadline in seconds (clamped to 15–3600). Default 600."},
		"defaultOptionIds": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional default option IDs applied if the question times out."},
		"placeholder":      map[string]any{"type": "string", "description": "Optional placeholder text for free-text input."},
	}, objectOutputSchema(map[string]any{
		"requestId": map[string]any{"type": "string", "description": "Question request identifier."},
		"status":    map[string]any{"type": "string", "enum": []string{"sent", "answered", "cancelled", "timeout"}, "description": "Question resolution status."},
		"summary":   map[string]any{"type": "string", "description": "Human-readable summary of the user's answer or status."},
		"text":      map[string]any{"type": "string", "description": "Free-text answer entered by the user when status is answered."},
		"selected":  map[string]any{"type": []string{"string", "array"}, "items": map[string]any{"type": "string"}, "description": "Selected option ID or array of option IDs when status is answered."},
	}, "requestId", "status", "summary"), "question")
}

func sessionSummaryItemSchema() map[string]any {
	return objectOutputSchema(map[string]any{
		"id":          map[string]any{"type": "string", "description": "Session ID or group ID."},
		"title":       map[string]any{"type": "string", "description": "Session or group title."},
		"kind":        map[string]any{"type": "string", "description": "Session kind (e.g. chat, acp, delegate, system, group)."},
		"status":      map[string]any{"type": "string", "description": "Session lifecycle status."},
		"model":       map[string]any{"type": "string", "description": "Configured model identifier when applicable."},
		"createdAt":   map[string]any{"type": "string", "description": "Creation timestamp (RFC3339)."},
		"updatedAt":   map[string]any{"type": "string", "description": "Last update timestamp (RFC3339)."},
		"peerAgentId": map[string]any{"type": "string", "description": "Peer Bot ID for bilateral agent-peer sessions."},
		"channel":     map[string]any{"type": "string", "description": "Channel tag (e.g. \"agent-peer\") when applicable."},
		"groupId":     map[string]any{"type": "string", "description": "Group chat ID when source is \"group\"."},
		"groupName":   map[string]any{"type": "string", "description": "Group chat name when source is \"group\"."},
		"sender":      map[string]any{"type": "string", "description": "Matched message sender name when source is \"group\"."},
		"snippet":     map[string]any{"type": "string", "description": "Matched text excerpt from search_sessions."},
		"matchType":   map[string]any{"type": "string", "description": "Matched event category from search_sessions."},
		"seq":         map[string]any{"type": "integer", "description": "Matched event sequence number for get_messages(around_seq)."},
	}, "id", "title", "kind", "createdAt", "updatedAt")
}

// Native definitions are shared with the downstream Space MCP surface. Only
// external MCP tools participate in deferred exposure.
func builtinToolDefinitions(agent Agent, workspace, hasSearchableMCP bool, platformWebDefaults platformWebToolDefaults) []agentTool {
	sessionItem := sessionSummaryItemSchema()

	tools := []agentTool{directBuiltinWithOutput("list_computers", "List this chat's Space computers and the immutable default selected for this run. No credentials are returned and no computer is provisioned. Use computerId on supported workspace tools to override this run default for that call only; overrides never change defaults.", map[string]any{}, objectOutputSchema(map[string]any{
		"computers": map[string]any{
			"type":        "array",
			"description": "Computers available in this Space.",
			"items": objectOutputSchema(map[string]any{
				"id":                 map[string]any{"type": "string", "description": "Computer ID accepted by computerId."},
				"spaceId":            map[string]any{"type": "string", "description": "Owning Space ID."},
				"name":               map[string]any{"type": "string", "description": "Display name of the computer."},
				"provider":           map[string]any{"type": "string", "enum": []string{"server", "remote_agent", "ssh", "temporary", "e2b", "railway"}, "description": "Execution provider."},
				"role":               map[string]any{"type": "string", "description": "Computer role in the Space (\"server\" or \"attached\")."},
				"runtimeNodeId":      map[string]any{"type": "string", "description": "Bound runtime node ID when applicable."},
				"capabilities":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Supported capabilities (commands, files, pty, browser, desktop, docker, restricted_commands)."},
				"idleSeconds":        map[string]any{"type": "integer", "description": "Idle timeout policy in seconds."},
				"maxLifetimeSeconds": map[string]any{"type": "integer", "description": "Maximum runtime lifetime in seconds."},
				"workspaceKind":      map[string]any{"type": "string", "description": "Workspace transport kind for the server computer (container, host, or local)."},
			}, "id", "spaceId", "name", "provider", "role", "capabilities", "idleSeconds", "maxLifetimeSeconds"),
		},
		"defaultComputerId": map[string]any{"type": []string{"string", "null"}, "description": "Immutable default computer ID selected for this run, or null."},
		"serverComputerId":  map[string]any{"type": []string{"string", "null"}, "description": "Space server computer ID, or null."},
	}, "computers", "defaultComputerId", "serverComputerId"))}
	if agent.EnableMemory {
		tools = append(tools,
			directBuiltinWithOutput("memory_search", "Search long-term memory across 1-on-1 DMs, group chats and past sessions using hybrid semantic, keyword and associative graph recall.", map[string]any{
				"query":    map[string]any{"type": "string", "description": "Search query (topics, user preferences, people, or past events)."},
				"layer":    map[string]any{"type": "string", "enum": []string{"fact", "preference", "episode", "social", "core", "note"}, "description": "Optional memory layer filter."},
				"scope":    map[string]any{"type": "string", "enum": []string{"all", "dm", "group", "chat", "global"}, "default": "all", "description": "Optional channel scope filter. Default recalls across all permitted scopes."},
				"group_id": map[string]any{"type": "string", "description": "Optional group chat ID (grp_...) to focus recall on a specific group."},
				"limit":    map[string]any{"type": "integer", "minimum": 1, "default": 8, "description": "Max results (clamped to 1–50). Default 8."},
			}, objectOutputSchema(map[string]any{
				"results": map[string]any{
					"type":        "array",
					"description": "Ranked recalled memories.",
					"items": objectOutputSchema(map[string]any{
						"id":         map[string]any{"type": "string", "description": "Memory ID."},
						"content":    map[string]any{"type": "string", "description": "Memory statement content."},
						"layer":      map[string]any{"type": "string", "description": "Cognitive memory layer."},
						"pinned":     map[string]any{"type": "boolean", "description": "Whether this memory is pinned."},
						"importance": map[string]any{"type": "string", "description": "Importance rating (\"1\"–\"5\")."},
						"createdAt":  map[string]any{"type": "string", "description": "Creation timestamp (RFC3339)."},
						"scope":      map[string]any{"type": "string", "description": "Channel scope kind when non-global (dm, group, chat)."},
						"scopeId":    map[string]any{"type": "string", "description": "Originating session or group ID when scoped."},
						"tags":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Associated keyword tags."},
						"metadata":   map[string]any{"type": "object", "description": "Additional memory metadata (e.g. title, channel, groupName)."},
						"score":      map[string]any{"type": "number", "description": "Similarity score when matched semantically."},
					}, "id", "content", "layer", "pinned", "importance", "createdAt"),
				},
			}, "results"), "query"),
			directBuiltinWithOutput("memory_remember", "Store or consolidate a durable memory (user preference, fact, episodic milestone or social dynamic) for recall across DMs and group chats.", map[string]any{
				"content":    map[string]any{"type": "string", "description": "Self-contained memory statement (non-empty)."},
				"title":      map[string]any{"type": "string", "description": "Optional short topic title."},
				"layer":      map[string]any{"type": "string", "enum": []string{"note", "fact", "preference", "episode", "social", "core"}, "default": "note", "description": "Memory cognitive layer. Default \"note\"."},
				"importance": map[string]any{"type": "string", "enum": []string{"1", "2", "3", "4", "5"}, "default": "3", "description": "Importance level as string \"1\" to \"5\". Default \"3\"."},
				"pinned":     map[string]any{"type": "boolean", "default": false, "description": "Pin high-priority core context so it is always recalled. Default false."},
				"tags":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional keyword tags."},
			}, objectOutputSchema(map[string]any{
				"id":     map[string]any{"type": "string", "description": "Stored or consolidated memory ID."},
				"layer":  map[string]any{"type": "string", "enum": []string{"note", "fact", "preference", "episode", "social", "core"}, "description": "Effective memory layer stored."},
				"stored": map[string]any{"type": "boolean", "description": "True when the memory has been persisted."},
			}, "id", "layer", "stored"), "content"),
		)
	}
	if workspace {
		tools = append(tools,
			directBuiltinWithOutput("fs_list", "List files and directories in a workspace directory.", map[string]any{
				"path": map[string]any{"type": "string", "default": ".", "description": `Directory path under /workspace. Default ".".`},
			}, objectOutputSchema(map[string]any{
				"path": map[string]any{"type": "string", "description": "Resolved workspace directory path."},
				"entries": map[string]any{
					"type":        "array",
					"description": "Directory entries.",
					"items": objectOutputSchema(map[string]any{
						"name":    map[string]any{"type": "string", "description": "Base filename or directory name."},
						"path":    map[string]any{"type": "string", "description": "Workspace-relative entry path."},
						"size":    map[string]any{"type": "integer", "description": "Size in bytes."},
						"mode":    map[string]any{"type": "string", "description": "Octal file permission mode (e.g. \"0644\")."},
						"modTime": map[string]any{"type": []string{"string", "number", "null"}, "description": "Last modification timestamp."},
						"isDir":   map[string]any{"type": "boolean", "description": "True if the entry is a directory."},
					}, "name", "path", "size", "mode", "isDir"),
				},
			}, "path", "entries")),
			directBuiltinWithOutput("fs_read", "Read a UTF-8 text file from the workspace.", map[string]any{
				"path":   map[string]any{"type": "string", "minLength": 1, "description": "File path under /workspace to read."},
				"offset": map[string]any{"type": "integer", "minimum": 0, "default": 0, "description": "0-based line offset to start reading from. Default 0."},
				"limit":  map[string]any{"type": "integer", "minimum": 1, "default": 65536, "description": "Max bytes to read (clamped to 1–262144). Default 65536."},
			}, objectOutputSchema(map[string]any{
				"path":    map[string]any{"type": "string", "description": "Resolved workspace file path."},
				"content": map[string]any{"type": "string", "description": "Text content for the requested line/byte window."},
				"size":    map[string]any{"type": "integer", "minimum": 0, "description": "Byte length of returned content."},
			}, "path", "content", "size"), "path"),
			directBuiltinWithOutput("fs_write", "Write or overwrite a text file in the workspace (creating parent directories as needed).", map[string]any{
				"path":    map[string]any{"type": "string", "minLength": 1, "description": "Destination file path under /workspace."},
				"content": map[string]any{"type": "string", "description": "Full text content to write to the file."},
			}, objectOutputSchema(map[string]any{
				"path":    map[string]any{"type": "string", "description": "Resolved workspace file path written."},
				"written": map[string]any{"type": "boolean", "description": "True when the file write succeeded."},
			}, "path", "written"), "path", "content"),
			directBuiltinWithOutput("shell_exec", "Run a shell command. Legacy host mode uses the configured host or workspace container without the restricted sandbox policy. Sandbox mode uses a restricted per-command container with a read-only workspace and no network, and requires a configured runner.", map[string]any{
				"command":        map[string]any{"type": "string", "minLength": 1, "description": "Shell command to run in the workspace (executed via bash -lc)."},
				"execution_mode": map[string]any{"type": "string", "enum": []string{"host", "sandbox"}, "description": "sandbox selects restricted per-command execution. host preserves existing workspace execution: bare host or workspace container according to workspace configuration. The response identifies the actual transport and whether the restricted policy applied. Runner enforcement cannot be disabled by this setting."},
				"timeout_ms":     map[string]any{"type": "integer", "minimum": 1, "default": 60000, "description": "Deadline in ms (clamped to 1000–300000). Default 60000."},
			}, shellExecOutputSchema(), "command"),
			directBuiltinWithOutput("codemode", "Compose tool calls in a JavaScript async function body inside the workspace (not a restricted JS sandbox). Use await searchTools(query, {limit, server, includeSchemas}) to discover tools and await describeTool(name) to inspect inputSchema/outputSchema. Call await tools[name](args), including deferred tools, without loading schemas into later turns. Promise.all/allSettled runs independent calls with up to 4 workers; await every call. text(value), console.log and return emit output (24 KB cap); intermediate results stay in the script. MCP results preserve isError/structuredContent. At most 128 calls including discovery; tool permissions and approvals still apply. Nested codemode/tool_execute is not allowed.", map[string]any{
				"code":       map[string]any{"type": "string", "minLength": 1, "description": "JavaScript async function body source (up to 256 KiB)."},
				"timeout_ms": map[string]any{"type": "integer", "minimum": 1, "default": 120000, "description": "Deadline in ms (clamped to 1000–600000). Default 120000."},
			}, objectOutputSchema(map[string]any{
				"output":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Text lines emitted via text(), console.log(), and the return value."},
				"wallMs":    map[string]any{"type": "integer", "minimum": 0, "description": "Total script execution duration in milliseconds."},
				"truncated": map[string]any{"type": "boolean", "description": "True when emitted output was truncated at the 24 KB cap."},
				"isError":   map[string]any{"type": "boolean", "description": "True when the script threw an uncaught exception."},
				"error":     map[string]any{"type": "string", "description": "Script failure message when isError is true."},
			}, "output", "wallMs", "truncated"), "code"),
			directBuiltinWithOutput("apply_patch", "Apply a unified diff patch to files in the workspace.", map[string]any{
				"patch": map[string]any{"type": "string", "minLength": 1, "description": "Unified diff patch (git apply / patch -p1 style)."},
			}, objectOutputSchema(map[string]any{
				"applied": map[string]any{"type": "boolean", "description": "True when the patch applied cleanly."},
				"stdout":  map[string]any{"type": "string", "description": "Patch command standard output."},
			}, "applied", "stdout"), "patch"),
			directBuiltinWithOutput("computer_screenshot", "Take a screenshot of the whole workspace desktop (all windows). Saved as PNG under /workspace/.zakura/screenshots; MCP clients also receive it as an image (JPEG, at most 1280px wide). For web pages prefer browser_snapshot or browser_screenshot.", map[string]any{}, objectOutputSchema(map[string]any{
				"path":  map[string]any{"type": "string", "description": "Workspace file path where the PNG screenshot was saved."},
				"size":  map[string]any{"type": "integer", "minimum": 0, "description": "PNG file size in bytes."},
				"image": toolImageOutputSchema(),
			}, "path", "size")),
			directBuiltinWithOutput("computer_click", "Click on the workspace desktop at pixel coordinates.", map[string]any{
				"x":          map[string]any{"type": "integer", "description": "Pixel x coordinate."},
				"y":          map[string]any{"type": "integer", "description": "Pixel y coordinate."},
				"button":     map[string]any{"type": "string", "enum": []string{"left", "right", "middle"}, "default": "left", "description": "Mouse button. Default \"left\"."},
				"count":      map[string]any{"type": "integer", "minimum": 1, "maximum": 3, "default": 1, "description": "Click count 1–3. Default 1. Use 2 for a double-click."},
				"move_first": map[string]any{"type": "boolean", "default": true, "description": "Move the pointer before clicking. Default true."},
			}, objectOutputSchema(map[string]any{
				"ok": map[string]any{"type": "boolean", "description": "True when the click succeeded."},
				"x":  map[string]any{"type": "integer", "description": "Clicked pixel x coordinate."},
				"y":  map[string]any{"type": "integer", "description": "Clicked pixel y coordinate."},
			}, "ok", "x", "y"), "x", "y"),
			directBuiltinWithOutput("computer_type", "Type text into the focused window on the workspace desktop.", map[string]any{
				"text":     map[string]any{"type": "string", "description": "Text to type."},
				"delay_ms": map[string]any{"type": "integer", "minimum": 0, "maximum": 200, "default": 25, "description": "Delay between keystrokes in ms (0–200). Default 25."},
			}, objectOutputSchema(map[string]any{
				"ok":    map[string]any{"type": "boolean", "description": "True when typing succeeded."},
				"typed": map[string]any{"type": "integer", "minimum": 0, "description": "Byte length of text typed."},
			}, "ok", "typed"), "text"),
			directBuiltinWithOutput("computer_key", "Press an X11 key or key combination (e.g. Return, Escape, Tab, BackSpace, ctrl+c) on the workspace desktop.", map[string]any{
				"key": map[string]any{"type": "string", "minLength": 1, "description": "X11 key name or '+' combination using letters and digits (e.g. Return, Escape, Tab, BackSpace, space, ctrl+c, alt+F4)."},
			}, objectOutputSchema(map[string]any{
				"ok":  map[string]any{"type": "boolean", "description": "True when the key event succeeded."},
				"key": map[string]any{"type": "string", "description": "Key or key combination sent."},
			}, "ok", "key"), "key"),
			directBuiltinWithOutput("desktop_info", "Inspect the workspace desktop: screen geometry, focused window and uptime.", map[string]any{}, objectOutputSchema(map[string]any{
				"geometry":      map[string]any{"type": []string{"string", "null"}, "description": "Screen width and height in pixels (e.g. \"1280 720\"), or null."},
				"focusedWindow": map[string]any{"type": []string{"string", "null"}, "description": "Focused X11 window title, or null."},
				"uptime":        map[string]any{"type": []string{"string", "null"}, "description": "System uptime text, or null."},
				"display":       map[string]any{"type": "string", "description": "X11 display identifier (e.g. \":99\")."},
			}, "geometry", "focusedWindow", "uptime", "display")),
			directBuiltinWithOutput("browser_open", "Open a URL in the workspace browser. Returns the page URL, title, visible text and its clickable/typeable elements with refs (same as browser_snapshot).", map[string]any{
				"url": map[string]any{"type": "string", "minLength": 1, "description": "http:// or https:// URL to open."},
			}, browserSnapshotOutputSchema(), "url"),
			directBuiltinWithOutput("browser_snapshot", "Read the current page in the workspace browser: URL, title, visible text and interactive elements, each with a ref (e.g. e12) to pass to browser_click or browser_type. Use this instead of screenshots or xdotool to find what to click.", map[string]any{}, browserSnapshotOutputSchema()),
			directBuiltinWithOutput("browser_click", "Click an element in the workspace browser with a real mouse click. Pass a ref from browser_snapshot (preferred) or a CSS selector.", map[string]any{
				"ref":        map[string]any{"type": "string", "pattern": "^e[0-9]+$", "description": "Element ref from the latest browser_snapshot, e.g. e12."},
				"selector":   map[string]any{"type": "string", "minLength": 1, "description": "CSS selector, used when no ref is given."},
				"timeout_ms": map[string]any{"type": "integer", "minimum": 1, "default": 5000, "description": "How long to wait for the element, in ms. Default 5000."},
			}, objectOutputSchema(map[string]any{
				"ok":      map[string]any{"type": "boolean", "description": "True when the element was clicked."},
				"clicked": map[string]any{"type": "string", "description": "The ref or selector that was clicked."},
				"url":     map[string]any{"type": "string", "description": "Page URL after the click."},
				"title":   map[string]any{"type": "string", "description": "Document title after the click."},
			}, "ok", "clicked", "title")),
			directBuiltinWithOutput("browser_type", "Type text into a field in the workspace browser, replacing its value. Target it with a ref from browser_snapshot or a CSS selector (omit both for the focused field). Set submit to press Enter.", map[string]any{
				"ref":      map[string]any{"type": "string", "pattern": "^e[0-9]+$", "description": "Element ref from the latest browser_snapshot, e.g. e7."},
				"selector": map[string]any{"type": "string", "description": "CSS selector, used when no ref is given."},
				"text":     map[string]any{"type": "string", "minLength": 1, "description": "Text to type."},
				"submit":   map[string]any{"type": "boolean", "default": false, "description": "Press Enter after typing. Default false."},
			}, objectOutputSchema(map[string]any{
				"ok":        map[string]any{"type": "boolean", "description": "True when the text was typed."},
				"typed":     map[string]any{"type": "integer", "minimum": 0, "description": "Number of characters typed."},
				"submitted": map[string]any{"type": "boolean", "description": "True when Enter was pressed."},
				"url":       map[string]any{"type": "string", "description": "Page URL after typing."},
				"title":     map[string]any{"type": "string", "description": "Document title after typing."},
			}, "ok", "typed", "title"), "text"),
			directBuiltinWithOutput("browser_back", "Go back to the previous page in the workspace browser.", map[string]any{}, objectOutputSchema(map[string]any{
				"ok":    map[string]any{"type": "boolean", "description": "True when the browser went back."},
				"url":   map[string]any{"type": "string", "description": "Page URL after going back."},
				"title": map[string]any{"type": "string", "description": "Document title after going back."},
			}, "ok", "url", "title")),
			directBuiltinWithOutput("browser_screenshot", "Capture the visible part of the current page in the workspace browser as a JPEG (at most 1280px wide). MCP clients receive the image itself; it is also saved under /workspace/.zakura/screenshots.", map[string]any{
				"max_width": map[string]any{"type": "integer", "minimum": 200, "maximum": 1280, "default": 1280, "description": "Maximum image width in pixels. Default 1280."},
			}, objectOutputSchema(map[string]any{
				"ok":       map[string]any{"type": "boolean", "description": "True when the screenshot was captured."},
				"url":      map[string]any{"type": "string", "description": "Page URL."},
				"title":    map[string]any{"type": "string", "description": "Document title."},
				"width":    map[string]any{"type": "integer", "minimum": 0, "description": "Image width in pixels."},
				"height":   map[string]any{"type": "integer", "minimum": 0, "description": "Image height in pixels."},
				"mimeType": map[string]any{"type": "string", "description": "Image MIME type (image/jpeg)."},
				"path":     map[string]any{"type": "string", "description": "Workspace path of the saved image, or empty when saving failed."},
				"image":    toolImageOutputSchema(),
			}, "ok", "width", "height", "mimeType")),
		)
	}
	if platformWebDefaults.webSearchEnabled {
		tools = append(tools, directBuiltin("web_search", "Search the web for current information. Returns plain-text ranked bullet items with title, URL and snippet (or \"No results found.\").", map[string]any{
			"query": map[string]any{"type": "string", "minLength": 1, "description": "Search query keywords."},
			"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 10, "default": 5, "description": "Max results (1–10). Default 5."},
		}, "query"))
	}
	if platformWebDefaults.webFetchEnabled {
		tools = append(tools, directBuiltin("web_fetch", "Fetch a public web page and return its extracted plain-text / Markdown content prefixed with \"# Content from <url>\".", map[string]any{
			"url":       map[string]any{"type": "string", "minLength": 1, "description": "Public http:// or https:// URL to fetch."},
			"max_bytes": map[string]any{"type": "integer", "minimum": 1, "maximum": 100000, "default": 20000, "description": "Max content bytes (1–100000). Default 20000."},
		}, "url"))
	}
	tools = append(tools,
		directBuiltinWithOutput("chat_read_file", "Read an uploaded file in this bot conversation by fileId in 16 KiB chunks. Continue at nextOffset until eof is true.", map[string]any{
			"fileId": map[string]any{"type": "string", "minLength": 1, "description": "Uploaded conversation attachment fileId."},
			"offset": map[string]any{"type": "integer", "minimum": 0, "default": 0, "description": "0-based byte offset to read from (pass nextOffset from the previous chunk). Default 0."},
		}, objectOutputSchema(map[string]any{
			"name":       map[string]any{"type": "string", "description": "Original attachment filename."},
			"size":       map[string]any{"type": "integer", "minimum": 0, "description": "Total file size in bytes."},
			"nextOffset": map[string]any{"type": "integer", "minimum": 0, "description": "Byte offset for the next chunk."},
			"eof":        map[string]any{"type": "boolean", "description": "True when the end of the file has been reached."},
			"text":       map[string]any{"type": "string", "description": "UTF-8 text chunk when the bytes are valid UTF-8."},
			"base64":     map[string]any{"type": "string", "description": "Base64-encoded binary chunk when the bytes are non-UTF-8."},
		}, "name", "size", "nextOffset", "eof"), "fileId"),
		directBuiltinWithOutput("chat_reply", "Deliver a chat message bubble and/or up to 10 files under your own identity (provide text, attachments, or both). In group chats, if new messages arrived while you were drafting, chat_reply returns {sent:false, status:\"new_messages_arrived\", newMessages} before sending so you can adapt or skip; pass acknowledgeLatest:true after incorporating them.", map[string]any{
			"text":              map[string]any{"type": "string", "description": "Conversational message text (up to 256 KiB; required unless attachments is non-empty). Bot bubbles render ONLY **bold** and [label](url) links — do not use other Markdown syntax (no # headings, code fences, backticks, tables, or blockquotes)."},
			"replyToMessageId":  map[string]any{"type": "string", "description": "Leave empty for normal replies to recent messages! ONLY set when replying to an old message buried several turns earlier to avoid ambiguity."},
			"acknowledgeLatest": map[string]any{"type": "boolean", "default": false, "description": "Set true when resending after reviewing newly arrived group messages."},
			"attachments": map[string]any{
				"type":        "array",
				"maxItems":    10,
				"description": "Optional files to attach (max 10, total inline payload up to 16 MiB). Each entry must either pass an existing fileId alone, or pass name with exactly one of text (UTF-8) or base64 (binary).",
				"items": map[string]any{"type": "object", "properties": map[string]any{
					"fileId": map[string]any{"type": "string", "description": "Existing conversation fileId to forward (do not combine with text or base64)."},
					"name":   map[string]any{"type": "string", "description": "Filename with extension when creating a new attachment from text or base64."},
					"text":   map[string]any{"type": "string", "description": "UTF-8 text contents for a newly created attachment (mutually exclusive with fileId and base64)."},
					"base64": map[string]any{"type": "string", "description": "Base64-encoded binary contents for a newly created attachment (mutually exclusive with fileId and text)."},
				}},
			},
		}, objectOutputSchema(map[string]any{
			"sent":      map[string]any{"type": "boolean", "description": "True if delivered; false if deferred because new group messages arrived."},
			"messageId": map[string]any{"type": "string", "description": "Delivered message ID when sent is true."},
			"seq":       map[string]any{"type": "integer", "description": "Group event sequence number when delivered in a group chat."},
			"status":    map[string]any{"type": "string", "description": "Status code such as \"new_messages_arrived\" when sent is false."},
			"latestSeq": map[string]any{"type": "integer", "description": "Latest group sequence number observed when new_messages_arrived."},
			"newMessages": map[string]any{
				"type":        "array",
				"description": "Newly arrived group messages when status is \"new_messages_arrived\".",
				"items": objectOutputSchema(map[string]any{
					"seq":        map[string]any{"type": "integer", "description": "Group message sequence number."},
					"messageId":  map[string]any{"type": "string", "description": "Group message ID."},
					"senderKind": map[string]any{"type": "string", "description": "Sender kind (\"user\" or \"bot\")."},
					"senderId":   map[string]any{"type": "string", "description": "Sender user or bot ID."},
					"senderName": map[string]any{"type": "string", "description": "Sender display name."},
					"text":       map[string]any{"type": "string", "description": "Message text content."},
				}, "seq", "messageId", "senderKind", "senderId", "senderName", "text"),
			},
			"instruction":      map[string]any{"type": "string", "description": "Follow-up coordination instruction when sent is false."},
			"deliveredSync":    map[string]any{"type": "boolean", "description": "True when replying synchronously to a waiting peer Bot."},
			"peerAgentId":      map[string]any{"type": "string", "description": "Peer Bot ID when replying inside a peer thread."},
			"peerName":         map[string]any{"type": "string", "description": "Peer Bot name when replying inside a peer thread."},
			"peerSessionId":    map[string]any{"type": "string", "description": "Bilateral peer session ID when replying inside a peer thread."},
			"sessionId":        map[string]any{"type": "string", "description": "Bilateral peer session ID alias."},
			"peerHop":          map[string]any{"type": "integer", "description": "Current peer message hop."},
			"autoWakePaused":   map[string]any{"type": "boolean", "description": "Peer response recorded without waking another bot at the hop limit."},
			"queued":           map[string]any{"type": "boolean", "description": "True when this peer reply is waiting to run."},
			"runId":            map[string]any{"type": "string", "description": "Triggered peer run ID if already started."},
			"threadId":         map[string]any{"type": "string", "description": "Root peer message ID of this discussion."},
			"replyToMessageId": map[string]any{"type": "string", "description": "Peer message this response refers to."},
			"duplicate":        map[string]any{"type": "boolean", "description": "This message was already accepted and was not delivered again."},
		}, "sent")),
		directBuiltinWithOutput("chat_react", "Add an emoji reaction (e.g. 👍, ❤️, 😂, 🎉, 👀) to a message in this Bot DM or Group Chat without sending a text bubble.", map[string]any{
			"messageId": map[string]any{"type": "string", "minLength": 1, "description": "Target messageId to react to."},
			"emoji":     map[string]any{"type": "string", "minLength": 1, "maxLength": 16, "description": "Single emoji (1–16 chars)."},
		}, objectOutputSchema(map[string]any{
			"reacted":   map[string]any{"type": "boolean", "description": "True when the emoji reaction was recorded."},
			"messageId": map[string]any{"type": "string", "description": "Reacted messageId (in Bot DM)."},
			"emoji":     map[string]any{"type": "string", "description": "Applied emoji (in Bot DM)."},
			"reaction":  map[string]any{"type": "object", "description": "Updated reaction state (in Group Chat)."},
		}, "reacted"), "messageId", "emoji"),
		directBuiltinWithOutput("chat_skip", "Conclude your group chat or peer turn silently without posting a message (e.g. when another member already answered or no reply is needed).", map[string]any{
			"reason": map[string]any{"type": "string", "description": "Optional brief internal reason for staying silent."},
		}, objectOutputSchema(map[string]any{
			"skipped": map[string]any{"type": "boolean", "description": "True when the turn was marked silent."},
		}, "skipped")),
		directBuiltinWithOutput("chat_group_send", "Post a message under your own identity into a Space Group Chat that you belong to (e.g. when a user in 1-on-1 DM asks you to sync, announce, or @mention a teammate in a shared group).", map[string]any{
			"groupId":          map[string]any{"type": "string", "description": "Target groupId (grp_...) of a group chat you belong to. Optional if groupName is provided or you belong to only one group."},
			"groupName":        map[string]any{"type": "string", "description": "Target group chat name in your Space. Optional if groupId is provided."},
			"text":             map[string]any{"type": "string", "minLength": 1, "description": "Message text to post in the group chat (up to 64 KiB; can include @MemberName mentions; supports ONLY **bold** and [label](url) links, no other Markdown)."},
			"replyToMessageId": map[string]any{"type": "string", "description": "Optional older messageId in that group chat to quote/reply to."},
		}, objectOutputSchema(map[string]any{
			"sent":      map[string]any{"type": "boolean", "description": "True when the message was posted to the group."},
			"groupId":   map[string]any{"type": "string", "description": "Target group chat ID."},
			"groupName": map[string]any{"type": "string", "description": "Target group chat name."},
			"messageId": map[string]any{"type": "string", "description": "Posted message ID."},
			"seq":       map[string]any{"type": "integer", "description": "Posted group event sequence number."},
		}, "sent", "groupId", "groupName", "messageId", "seq"), "text"),
		directBuiltinWithOutput("chat_dm", "Deliver a private 1-on-1 Direct Message to the user's private Bot DM thread with you (e.g. when in a Group Chat and asked to DM detailed/sensitive info privately without spamming the group).", map[string]any{
			"text":   map[string]any{"type": "string", "minLength": 1, "description": "Private 1-on-1 message text to send to the user's DM with you (up to 64 KiB; supports ONLY **bold** and [label](url) links, no other Markdown)."},
			"userId": map[string]any{"type": "string", "description": "Optional target userId in this group; defaults to the active human speaker."},
		}, objectOutputSchema(map[string]any{
			"sent":      map[string]any{"type": "boolean", "description": "True when the private DM was delivered."},
			"userId":    map[string]any{"type": "string", "description": "Recipient user ID."},
			"agentId":   map[string]any{"type": "string", "description": "Sending Bot Agent ID."},
			"sessionId": map[string]any{"type": "string", "description": "Target 1-on-1 Bot DM session ID."},
			"messageId": map[string]any{"type": "string", "description": "Delivered DM message ID."},
		}, "sent", "userId", "agentId", "sessionId", "messageId"), "text"),
		directBuiltinWithOutput("bot_talk", "Contact another Bot in the same Space, scoped to this user and project in Bot mode. Send proactively or follow up with replyToMessageId. By default wait for its answer; wait:false starts background work, expectsReply:false (or conclude:true) is a final note with no wake-up. A sent receipt confirms acceptance, not task completion.", map[string]any{
			"idempotencyKey":   map[string]any{"type": "string", "maxLength": 200, "description": "Optional stable key for retries of the same message from this session, even across runs. Never reuse for another message."},
			"expectsReply":     map[string]any{"type": "boolean", "default": true, "description": "Set false for a final response or notification that should not wake the recipient."},
			"replyToMessageId": map[string]any{"type": "string", "description": "Follow up on a received message from this peer using its replyId or a get_messages inbound messageId. Automatic inside a peer turn."},
			"target":           map[string]any{"type": "string", "minLength": 1, "description": "Target peer Bot ID, name, or slug in this Space (e.g. '新 Agent')."},
			"message":          map[string]any{"type": "string", "minLength": 1, "description": "Private message content to send to the peer Bot (1 byte to 32 KiB)."},
			"wait":             map[string]any{"type": "boolean", "default": true, "description": "Wait synchronously for the peer Bot's private reply and return it directly (default true from Group/DM/Chat/Routine turns; forced false inside peer inbox turns)."},
			"conclude":         map[string]any{"type": "boolean", "default": false, "description": "Set true when sending a final wrap-up/FYI note that does not require another reply bounce from the peer."},
			"timeoutSeconds":   map[string]any{"type": "integer", "minimum": 1, "default": 120, "description": "Optional wait deadline in seconds when wait:true (default 120, clamped to max 240)."},
		}, objectOutputSchema(map[string]any{
			"sent":                 map[string]any{"type": "boolean", "description": "True when the message was recorded in the bilateral peer thread."},
			"messageId":            map[string]any{"type": "string", "description": "Outbound peer message ID."},
			"peerAgentId":          map[string]any{"type": "string", "description": "Resolved peer Bot Agent ID."},
			"peerName":             map[string]any{"type": "string", "description": "Resolved peer Bot display name."},
			"peerSessionId":        map[string]any{"type": "string", "description": "Persistent bilateral peer session ID."},
			"threadId":             map[string]any{"type": "string", "description": "Root peer message ID of this discussion."},
			"replyToMessageId":     map[string]any{"type": "string", "description": "Peer message this response refers to."},
			"duplicate":            map[string]any{"type": "boolean", "description": "This message was already accepted and was not delivered again."},
			"replied":              map[string]any{"type": "boolean", "description": "True when the peer Bot replied synchronously."},
			"skipped":              map[string]any{"type": "boolean", "description": "True when the peer Bot concluded silently via chat_skip."},
			"reply":                map[string]any{"type": "string", "description": "Peer Bot's private reply text when replied is true."},
			"reason":               map[string]any{"type": "string", "description": "Peer Bot's skip reason when skipped is true."},
			"replyId":              map[string]any{"type": "string", "description": "Peer Bot's reply message ID."},
			"timedOut":             map[string]any{"type": "boolean", "description": "True if synchronous wait timed out while the peer continues in the background."},
			"queued":               map[string]any{"type": "boolean", "description": "True if queued behind an active peer run (when wait is false)."},
			"runId":                map[string]any{"type": "string", "description": "Triggered peer run ID when async or timed out."},
			"sessionId":            map[string]any{"type": "string", "description": "Bilateral peer session ID alias."},
			"peerHop":              map[string]any{"type": "integer", "description": "Autonomous peer message hop counter."},
			"deliveredSync":        map[string]any{"type": "boolean", "description": "True when answering an active synchronous waiter."},
			"concluded":            map[string]any{"type": "boolean", "description": "True when delivered passively with conclude:true."},
			"autoWakePaused":       map[string]any{"type": "boolean", "description": "True when autonomous hop limit paused further auto-wakeups."},
			"peerAlreadyInitiated": map[string]any{"type": "boolean", "description": "True when the peer simultaneously initiated a synchronous discussion with you."},
			"note":                 map[string]any{"type": "string", "description": "Coordination note when timed out, paused, or simultaneous."},
		}, "sent", "messageId", "peerAgentId", "peerName", "peerSessionId"), "target", "message"),
		askUserToolDefinition(),
	)
	tools = append(tools,
		directBuiltinWithOutput("list_sessions", "List recent sessions for this agent.", map[string]any{
			"limit": map[string]any{"type": "integer", "minimum": 1, "default": 20, "description": "Max sessions (clamped to 1–100). Default 20."},
			"kind":  map[string]any{"type": "string", "description": "Optional filter by session kind (e.g. chat, acp, delegate, system)."},
		}, objectOutputSchema(map[string]any{
			"sessions": map[string]any{"type": "array", "description": "Recent sessions ordered by most recent activity.", "items": sessionItem},
		}, "sessions")),
		directBuiltinWithOutput("search_sessions", "Search owned history across DMs, group chats and sessions for messages, tool calls, file paths, failures and summaries. Returns snippets and sequence numbers.", map[string]any{
			"source":     map[string]any{"type": "string", "enum": []string{"agent", "group", "gateway"}, "default": "agent", "description": "Default \"agent\" (1-on-1 DMs & chat sessions). Use \"group\" to search group chats you belong to, or \"gateway\" for recorded AI Gateway conversations in your Space."},
			"query":      map[string]any{"type": "string", "description": "Literal text or file path to search; required unless kind is \"error\" or \"delegate\"."},
			"kind":       map[string]any{"type": "string", "enum": []string{"all", "message", "tool", "error", "summary", "delegate"}, "default": "all", "description": "Event category filter (\"error\" and \"delegate\" work even without query). Default \"all\"."},
			"session_id": map[string]any{"type": "string", "description": "Optional session ID or group ID (grp_...) to restrict search to a single thread."},
			"limit":      map[string]any{"type": "integer", "minimum": 1, "default": 20, "description": "Max results (clamped to 1–100). Default 20."},
		}, objectOutputSchema(map[string]any{
			"query":    map[string]any{"type": "string", "description": "Normalized search query."},
			"source":   map[string]any{"type": "string", "enum": []string{"agent", "group", "gateway"}, "description": "Searched history source."},
			"sessions": map[string]any{"type": "array", "description": "Matching session or group hits with snippet and seq.", "items": sessionItem},
		}, "query", "source", "sessions")),
		directBuiltinWithOutput("get_messages", "Read recent messages or around_seq transcript events from a 1-on-1 session, peer bot thread, group chat, or gateway conversation.", map[string]any{
			"source":     map[string]any{"type": "string", "enum": []string{"agent", "group", "gateway"}, "default": "agent", "description": "Default \"agent\". Use \"group\" to read a group chat transcript (pass groupId as session_id, or omit session_id when currently in a group turn), or \"gateway\" for recorded AI Gateway conversations."},
			"peer_agent": map[string]any{"type": "string", "description": "Optional peer Bot ID, name, or slug in your Space to directly read your persistent private bot-to-bot conversation history with that peer."},
			"around_seq": map[string]any{"type": "integer", "minimum": 1, "description": "Read transcript evidence near a sequence number returned by search_sessions. Returns an events array (including tool activity, errors and summaries) for agent/gateway sessions, or nearby messages for group chats."},
			"query":      map[string]any{"type": "string", "description": "Optional case-insensitive literal text filter on message content."},
			"session_id": map[string]any{"type": "string", "description": "Session ID or group ID (grp_...). Defaults to the current session."},
			"limit":      map[string]any{"type": "integer", "minimum": 1, "default": 200, "description": "Max messages to return (default 200; up to 1000 for sessions or 500 for groups)."},
		}, objectOutputSchema(map[string]any{
			"sessionId": map[string]any{"type": "string", "description": "Resolved session ID (for agent/gateway queries)."},
			"groupId":   map[string]any{"type": "string", "description": "Resolved group chat ID (for group queries)."},
			"groupName": map[string]any{"type": "string", "description": "Group chat name (for group queries)."},
			"messages": map[string]any{
				"type":        "array",
				"description": "Chronological messages when around_seq is omitted (or for group chats).",
				"items": objectOutputSchema(map[string]any{
					"seq":              map[string]any{"type": "integer", "description": "Event sequence number."},
					"role":             map[string]any{"type": "string", "enum": []string{"user", "assistant"}, "description": "Normalized message role."},
					"content":          map[string]any{"type": "string", "description": "Message text content."},
					"createdAt":        map[string]any{"type": "string", "description": "Timestamp (RFC3339)."},
					"speaker":          map[string]any{"type": "string", "description": "Speaker display name in group or peer threads."},
					"senderKind":       map[string]any{"type": "string", "description": "Sender kind (\"user\" or \"bot\") in group chats."},
					"senderId":         map[string]any{"type": "string", "description": "Sender ID in group chats."},
					"senderAgentId":    map[string]any{"type": "string", "description": "Sending Bot ID in peer threads."},
					"recipientAgentId": map[string]any{"type": "string", "description": "Receiving Bot ID in peer threads."},
					"messageId":        map[string]any{"type": "string", "description": "Stable peer message ID."},
					"threadId":         map[string]any{"type": "string", "description": "Root peer message ID of the discussion."},
					"replyToMessageId": map[string]any{"type": "string", "description": "Peer message being answered."},
					"expectsReply":     map[string]any{"type": "boolean", "description": "False for a final peer notification."},
					"peerDirection":    map[string]any{"type": "string", "description": "Peer message direction (\"inbound\" or \"outbound\")."},
				}, "seq", "role", "content", "createdAt"),
			},
			"events": map[string]any{
				"type":        "array",
				"description": "Nearby transcript events when around_seq is set on agent/gateway sessions.",
				"items": objectOutputSchema(map[string]any{
					"seq":  map[string]any{"type": "integer", "description": "Event sequence number."},
					"type": map[string]any{"type": "string", "description": "Event type (e.g. user_message, assistant_message, tool_call_result, run_error)."},
					"text": map[string]any{"type": "string", "description": "Extracted event text excerpt."},
				}, "seq", "type", "text"),
			},
		})),
		directBuiltinWithOutput("import_session", "Create a new chat session populated from a chronological list of messages.", map[string]any{
			"title": map[string]any{"type": "string", "default": "Imported session", "description": "Session title. Default \"Imported session\"."},
			"messages": map[string]any{
				"type":        "array",
				"minItems":    1,
				"description": "Non-empty chronological list of user and assistant messages to import.",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"role":    map[string]any{"type": "string", "enum": []string{"user", "assistant"}, "description": "Message author role (\"user\" or \"assistant\")."},
						"content": map[string]any{"type": "string", "description": "Message text content."},
					},
					"required": []string{"role", "content"},
				},
			},
		}, objectOutputSchema(map[string]any{
			"sessionId": map[string]any{"type": "string", "description": "Created session ID."},
			"imported":  map[string]any{"type": "integer", "minimum": 1, "description": "Number of imported messages."},
		}, "sessionId", "imported"), "messages"),
		directBuiltinWithOutput("list_routines", "List cron automation routines configured for this agent.", map[string]any{}, objectOutputSchema(map[string]any{
			"routines": map[string]any{
				"type":        "array",
				"description": "Configured automation routines.",
				"items": objectOutputSchema(map[string]any{
					"id":                 map[string]any{"type": "string", "description": "Routine ID."},
					"name":               map[string]any{"type": "string", "description": "Routine display name."},
					"enabled":            map[string]any{"type": "boolean", "description": "Whether the routine is active."},
					"schedule":           map[string]any{"type": "string", "description": "Cron schedule expression."},
					"nextRunAt":          map[string]any{"type": []string{"string", "null"}, "description": "Next scheduled UTC run timestamp, or null."},
					"lastRunAt":          map[string]any{"type": []string{"string", "null"}, "description": "Most recent run timestamp, or null."},
					"lastStatus":         map[string]any{"type": []string{"string", "null"}, "description": "Most recent run status, or null."},
					"bypassToolApproval": map[string]any{"type": "boolean", "description": "Whether always-ask tool approvals are bypassed."},
				}, "id", "name", "enabled", "schedule", "bypassToolApproval"),
			},
		}, "routines")),
		directBuiltinWithOutput("create_routine", "Create an enabled UTC cron automation routine for this agent.", map[string]any{
			"name":               map[string]any{"type": "string", "minLength": 1, "description": "Human-readable routine name."},
			"prompt":             map[string]any{"type": "string", "minLength": 1, "description": "Task prompt executed on each scheduled run."},
			"schedule":           map[string]any{"type": "string", "minLength": 1, "description": "5-field UTC cron expression or macro, e.g. \"0 * * * *\", \"0 9 * * 1-5\", or \"@hourly\"."},
			"bypassToolApproval": map[string]any{"type": "boolean", "default": false, "description": "Must be false or omitted when called by an Agent (enabling approval bypass requires user configuration in the UI). Default false."},
		}, objectOutputSchema(map[string]any{
			"id":                 map[string]any{"type": "string", "description": "Created routine ID."},
			"name":               map[string]any{"type": "string", "description": "Routine name."},
			"schedule":           map[string]any{"type": "string", "description": "Normalized cron expression."},
			"nextRunAt":          map[string]any{"type": []string{"string", "null"}, "description": "Next scheduled UTC run timestamp."},
			"bypassToolApproval": map[string]any{"type": "boolean", "description": "Approval bypass state (false)."},
		}, "id", "name", "schedule", "bypassToolApproval"), "name", "prompt", "schedule"),
		directBuiltinWithOutput("update_routine", "Update an existing routine's name, prompt, schedule or enabled state.", map[string]any{
			"id":                 map[string]any{"type": "string", "minLength": 1, "description": "Routine ID from list_routines."},
			"name":               map[string]any{"type": "string", "description": "Optional updated routine name."},
			"prompt":             map[string]any{"type": "string", "description": "Optional updated task prompt."},
			"schedule":           map[string]any{"type": "string", "description": "Optional updated cron expression (e.g. \"0 * * * *\" or \"@daily\")."},
			"enabled":            map[string]any{"type": "boolean", "description": "Optional enabled state (true to resume, false to pause)."},
			"bypassToolApproval": map[string]any{"type": "boolean", "description": "May only be set to false by an Agent to disable approval bypass (enabling requires user configuration in the UI)."},
		}, objectOutputSchema(map[string]any{
			"id":                 map[string]any{"type": "string", "description": "Updated routine ID."},
			"enabled":            map[string]any{"type": "boolean", "description": "Effective enabled state."},
			"schedule":           map[string]any{"type": "string", "description": "Effective cron schedule."},
			"nextRunAt":          map[string]any{"type": []string{"string", "null"}, "description": "Next scheduled UTC run timestamp, or null when paused."},
			"bypassToolApproval": map[string]any{"type": "boolean", "description": "Effective approval bypass state."},
		}, "id", "enabled", "schedule", "bypassToolApproval"), "id"),
		directBuiltinWithOutput("pause_routine", "Pause an automation routine so scheduled triggers stop firing until re-enabled.", map[string]any{
			"id": map[string]any{"type": "string", "minLength": 1, "description": "Routine ID to pause."},
		}, objectOutputSchema(map[string]any{
			"id":      map[string]any{"type": "string", "description": "Paused routine ID."},
			"enabled": map[string]any{"type": "boolean", "description": "Updated enabled state (false)."},
		}, "id", "enabled"), "id"),
		directBuiltinWithOutput("delete_routine", "Permanently delete an automation routine.", map[string]any{
			"id": map[string]any{"type": "string", "minLength": 1, "description": "Routine ID to delete."},
		}, objectOutputSchema(map[string]any{
			"deleted": map[string]any{"type": "boolean", "description": "True when the routine was deleted."},
			"id":      map[string]any{"type": "string", "description": "Deleted routine ID."},
		}, "deleted", "id"), "id"),
		directBuiltinWithOutput("run_routine", "Trigger an automation routine immediately.", map[string]any{
			"id": map[string]any{"type": "string", "minLength": 1, "description": "Routine ID to run now."},
		}, objectOutputSchema(map[string]any{
			"runId":     map[string]any{"type": "string", "description": "Automation run ID."},
			"id":        map[string]any{"type": "string", "description": "Automation run ID alias."},
			"sessionId": map[string]any{"type": []string{"string", "null"}, "description": "Execution session ID, or null."},
			"status":    map[string]any{"type": "string", "description": "Initial or current automation run status."},
			"prompt":    map[string]any{"type": "string", "description": "Executed routine prompt."},
		}, "runId", "id", "status", "prompt"), "id"),
		directBuiltinWithOutput("list_automation_runs", "List recent automation runs for this agent.", map[string]any{
			"limit": map[string]any{"type": "integer", "minimum": 1, "default": 20, "description": "Max runs (clamped to 1–100). Default 20."},
		}, objectOutputSchema(map[string]any{
			"runs": map[string]any{
				"type":        "array",
				"description": "Recent automation run records.",
				"items": objectOutputSchema(map[string]any{
					"id":         map[string]any{"type": "string", "description": "Automation run ID."},
					"kind":       map[string]any{"type": "string", "description": "Trigger kind (e.g. cron, manual)."},
					"status":     map[string]any{"type": "string", "description": "Run status (running, completed, failed, cancelled)."},
					"prompt":     map[string]any{"type": "string", "description": "Executed prompt."},
					"resultText": map[string]any{"type": []string{"string", "null"}, "description": "Result summary text, or null."},
					"error":      map[string]any{"type": []string{"string", "null"}, "description": "Failure message, or null."},
					"createdAt":  map[string]any{"type": "string", "description": "Start timestamp (RFC3339)."},
				}, "id", "kind", "status", "prompt", "createdAt"),
			},
		}, "runs")),
		directBuiltin("space_bots", "Manage bots and decentralized group chats in the current Space. Use action='list' to list all bots (kind='bot', returning an array of bot/group records) and groups (kind='group'); action='create' to create a bot (returns {id, name}); action='group' to create a new decentralized group chat (requires name and members, returns {id, name, kind:'group', spaceId, members}); action='rename' to rename a bot or group (returns {id, name, ...}); or action='send' to send a private message to a peer bot (prefer bot_talk for synchronous/multi-round private discussion).", map[string]any{
			"action":         map[string]any{"type": "string", "enum": []string{"list", "create", "rename", "send", "group"}, "description": "Operation: 'list' lists bots and groups in this Space; 'create' creates a new bot (requires name); 'group' creates a new group chat (requires name and members, does NOT list groups); 'rename' renames a bot or group (requires target and name); 'send' messages a peer bot (requires target and message)."},
			"target":         map[string]any{"type": "string", "description": "For send or rename: target bot/group ID or name."},
			"name":           map[string]any{"type": "string", "description": "Required for create, group, and rename (1–100 chars): display name for the bot or group chat. When creating a group and the user gave no name, choose a concise descriptive name."},
			"message":        map[string]any{"type": "string", "description": "Required for send: private message text to deliver to target peer bot (up to 32 KiB)."},
			"wait":           map[string]any{"type": "boolean", "description": "For send: wait synchronously for the peer bot's reply."},
			"conclude":       map[string]any{"type": "boolean", "default": false, "description": "For send: mark as final wrap-up FYI note."},
			"timeoutSeconds": map[string]any{"type": "integer", "minimum": 1, "description": "For send when wait:true: wait deadline in seconds (clamped to max 240)."},
			"instructions":   map[string]any{"type": "string", "description": "For create or group: optional role/objective/topic description (up to 4000 chars). A new bot cannot see your conversation; use send or bot_talk for an immediate task."},
			"members":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Required for group: 2–8 distinct bot IDs (kind='bot' only, never group IDs) in this Space; include your own bot ID when you should also be a member."},
		}, "action"),
		acpTaskTool(),
		acpAgentsToolDefinition(),
		directBuiltinWithOutput("delegate_agent", "Delegate a self-contained task to another agent in the same Space and wait synchronously for its final response.", map[string]any{
			"agent":  map[string]any{"type": "string", "minLength": 1, "description": "Target agent ID, slug, or name in the same Space."},
			"prompt": map[string]any{"type": "string", "minLength": 1, "description": "Self-contained task prompt (the target agent cannot see your current conversation)."},
		}, objectOutputSchema(map[string]any{
			"childSessionId": map[string]any{"type": "string", "description": "Created delegated child session ID."},
			"childAgentId":   map[string]any{"type": "string", "description": "Resolved target agent ID."},
			"status":         map[string]any{"type": "string", "description": "Completed run status (\"completed\")."},
			"response":       map[string]any{"type": "string", "description": "Final assistant message produced by the delegated agent."},
		}, "childSessionId", "childAgentId", "status", "response"), "agent", "prompt"),
	)
	if hasSearchableMCP {
		tools = append(tools,
			directBuiltinWithOutput("list_mcp_resources", "List resources provided by MCP servers. Resources share data such as files, database schemas or application-specific information. Prefer resources over web search when possible.", map[string]any{
				"server": map[string]any{"type": "string", "description": "MCP server name, component ref or mcp__ slug. Omit to list every server with resources."},
				"cursor": map[string]any{"type": "string", "description": "Opaque cursor from a previous call with the same server; omit for the first page (only valid when server is set)."},
			}, objectOutputSchema(map[string]any{
				"server": map[string]any{"type": "string", "description": "Matched MCP server name when server filter was provided."},
				"resources": map[string]any{
					"type":        "array",
					"description": "Available MCP resources.",
					"items": objectOutputSchema(map[string]any{
						"server":      map[string]any{"type": "string", "description": "MCP server name."},
						"uri":         map[string]any{"type": "string", "description": "Resource URI accepted by read_mcp_resource."},
						"name":        map[string]any{"type": "string", "description": "Resource identifier name."},
						"title":       map[string]any{"type": "string", "description": "Optional human-readable title."},
						"description": map[string]any{"type": "string", "description": "Optional resource description."},
						"mimeType":    map[string]any{"type": "string", "description": "Optional MIME type."},
					}, "server", "uri"),
				},
				"nextCursor":     map[string]any{"type": "string", "description": "Pagination cursor for the next page when server was specified."},
				"truncated":      map[string]any{"type": "boolean", "description": "True when oversized JSON output was spilled to fullOutputPath."},
				"preview":        map[string]any{"type": "string", "description": "JSON preview when truncated is true."},
				"fullOutputPath": map[string]any{"type": "string", "description": "Workspace file path of full JSON when truncated is true."},
			})),
			directBuiltinWithOutput("list_mcp_resource_templates", "List parameterized URI resource templates provided by MCP servers.", map[string]any{
				"server": map[string]any{"type": "string", "description": "MCP server name, component ref or mcp__ slug. Omit to list every server with resource templates."},
			}, objectOutputSchema(map[string]any{
				"server": map[string]any{"type": "string", "description": "Matched MCP server name when server filter was provided."},
				"templates": map[string]any{
					"type":        "array",
					"description": "Available MCP resource URI templates.",
					"items": objectOutputSchema(map[string]any{
						"server":      map[string]any{"type": "string", "description": "MCP server name."},
						"uriTemplate": map[string]any{"type": "string", "description": "RFC 6570 URI template."},
						"name":        map[string]any{"type": "string", "description": "Template name."},
						"title":       map[string]any{"type": "string", "description": "Optional human-readable title."},
						"description": map[string]any{"type": "string", "description": "Optional template description."},
						"mimeType":    map[string]any{"type": "string", "description": "Optional MIME type."},
					}, "server", "uriTemplate"),
				},
				"nextCursor":     map[string]any{"type": "string", "description": "Pagination cursor if more templates remain."},
				"truncated":      map[string]any{"type": "boolean", "description": "True when oversized JSON output was spilled to fullOutputPath."},
				"preview":        map[string]any{"type": "string", "description": "JSON preview when truncated is true."},
				"fullOutputPath": map[string]any{"type": "string", "description": "Workspace file path of full JSON when truncated is true."},
			})),
			directBuiltinWithOutput("read_mcp_resource", "Read a specific resource from an MCP server given the server name and resource URI.", map[string]any{
				"server": map[string]any{"type": "string", "minLength": 1, "description": "MCP server name, component ref, or mcp__ slug matching list_mcp_resources. Optional for zakura-mcp:// URIs."},
				"uri":    map[string]any{"type": "string", "minLength": 1, "description": "Resource URI from list_mcp_resources, or a zakura-mcp:// URI from an MCP tool result's resource link."},
			}, objectOutputSchema(map[string]any{
				"server": map[string]any{"type": "string", "description": "Resolved MCP server name."},
				"uri":    map[string]any{"type": "string", "description": "Requested resource URI."},
				"contents": map[string]any{
					"type":        "array",
					"description": "Resource content items (text or base64 blob).",
					"items": objectOutputSchema(map[string]any{
						"uri":      map[string]any{"type": "string", "description": "Content item URI."},
						"mimeType": map[string]any{"type": "string", "description": "Optional MIME type."},
						"text":     map[string]any{"type": "string", "description": "UTF-8 text payload when text-based."},
						"blob":     map[string]any{"type": "string", "description": "Base64-encoded binary payload when binary."},
					}, "uri"),
				},
				"truncated":      map[string]any{"type": "boolean", "description": "True when oversized JSON output was spilled to fullOutputPath."},
				"preview":        map[string]any{"type": "string", "description": "JSON preview when truncated is true."},
				"fullOutputPath": map[string]any{"type": "string", "description": "Workspace file path of full JSON when truncated is true."},
			}), "server", "uri"),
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
	tools = append(tools, toolSearchDefinition(), toolExecuteDefinition())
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
