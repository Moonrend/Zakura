// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Direct declarations, discovery and nested calls all use the same view.
// The cached Agent catalog is shared across sessions and must stay immutable.
func sessionToolCatalog(ctx context.Context, sess Session, catalog agentCatalog) agentCatalog {
	if o := sessionBotOrigin(sess); o.BotMode {
		catalog = scopedBotCatalog(catalog, o)
	} else {
		catalog.Tools = append([]agentTool(nil), catalog.Tools...)
	}
	disabled := disabledToolsFromContext(ctx)
	delegationDisabled := toolNameDisabled(disabled, "delegate_agent")
	for i, tool := range catalog.Tools {
		// Hide disabled tools from MCP hint examples as well as discovery.
		if toolNameDisabled(disabled, tool.Name) ||
			(tool.Name == "acp_task" && (delegationDisabled || !acpTaskCaller(sess))) ||
			(tool.Name == "bot_work" && delegationDisabled) {
			catalog.Tools[i].Exposure = "hidden"
		}
	}
	return catalog
}

func isBuiltinToolName(name string) bool {
	switch name {
	case "list_computers", "memory_search", "memory_remember", "fs_list", "fs_read", "fs_write", "shell_exec",
		"list_sessions", "search_sessions", "get_messages", "import_session",
		"list_routines", "create_routine", "update_routine", "pause_routine", "delete_routine", "run_routine",
		"list_automation_runs", "delegate_agent", "space_bots", "acp_agents", "apply_patch",
		"computer_screenshot", "computer_click", "computer_type", "computer_key", "desktop_info",
		"browser_open", "browser_snapshot", "browser_click", "browser_type", "browser_back", "browser_screenshot", "web_search", "web_fetch",
		"list_mcp_resources", "list_mcp_resource_templates", "read_mcp_resource":
		return true
	}
	return false
}

func (h *handler) dispatchAgentTool(ctx context.Context, tenant, agent, session, toolCallID, name string, args json.RawMessage) (json.RawMessage, error) {
	ctx, policyErr := h.botToolContext(ctx, tenant, agent, session, name, args)
	if policyErr != nil {
		return nil, policyErr
	}
	args, policyErr = h.sandboxToolPolicy(ctx, tenant, agent, name, args)
	if policyErr != nil {
		return nil, policyErr
	}
	// Upstream MCP input requests (elicitation, task input) reach this run's
	// user, when the run has one.
	ctx = h.withMCPRunBroker(ctx, tenant, agent, session, toolCallID)
	if toolDisabled(ctx, name) {
		return nil, fmt.Errorf("tool %s is disabled for this run", name)
	}
	if computerBoundTool(name) {
		exec, err := h.resolveExecutionGuard(ctx, tenant, agent, session, args)
		if err != nil {
			return nil, err
		}
		if exec != nil {
			ctx = context.WithValue(ctx, computerExecKey{}, exec)
		}
	}
	switch {
	case name == "list_skills" || name == "read_skill":
		a, err := h.store.GetAgent(ctx, tenant, agent)
		if err != nil {
			return nil, err
		}
		return h.runSkillTool(ctx, tenant, a.SpaceID, agent, name, args)
	case name == "list_computers":
		return h.runListComputers(ctx, tenant, agent, session)
	case name == "tool_search":
		return h.runToolSearchTool(ctx, tenant, agent, session, toolCallID, args)
	case name == "tool_execute":
		return h.runToolExecute(ctx, tenant, agent, session, toolCallID, args)
	case name == "codemode":
		return h.runCodemodeTool(ctx, tenant, agent, session, toolCallID, args)
	case name == "chat_read_file":
		return h.readConversationFile(ctx, tenant, agent, session, args)
	case name == "chat_reply":
		return h.runChatReply(ctx, tenant, agent, session, toolCallID, args)
	case name == "chat_react":
		return h.runChatReact(ctx, tenant, agent, session, args)
	case name == "chat_skip":
		return h.runChatSkip(ctx, tenant, agent, session, args)
	case name == "chat_group_send":
		return h.runChatGroupSend(ctx, tenant, agent, session, toolCallID, args)
	case name == "chat_dm":
		return h.runChatDM(ctx, tenant, agent, session, toolCallID, args)
	case name == "acp_task":
		return h.runACPTask(ctx, tenant, agent, session, toolCallID, args)
	case name == "bot_work":
		return h.runBotWork(ctx, tenant, agent, session, toolCallID, args)
	case name == "bot_talk":
		return h.runBotTalk(ctx, tenant, agent, session, toolCallID, args)
	case name == "ask_user":
		return h.runAskUserTool(ctx, tenant, agent, session, toolCallID, args)
	case isBuiltinToolName(name):
		return h.runBuiltinToolForSession(ctx, tenant, agent, session, toolCallID, name, args)
	case strings.HasPrefix(name, "mcp__"):
		return h.runCatalogMCPTool(ctx, tenant, agent, name, args)
	default:
		parts := strings.SplitN(name, ":", 2)
		if len(parts) != 2 {
			return nil, errors.New("qualified tool name must be instanceId:tool")
		}
		inst, e := h.getMCPInstance(ctx, tenant, parts[0])
		if e != nil {
			return nil, e
		}
		result, e := h.runAgentMCPCall(ctx, tenant, agent, inst, "tools/call", map[string]any{"name": parts[1], "arguments": json.RawMessage(args)})
		if e != nil {
			return nil, e
		}
		return h.capToolResultJSON(ctx, tenant, agent, qualifyMCPToolResultResources(inst.ID, result), sanitizeToolName(parts[1])), nil
	}
}

func (h *handler) runToolSearchTool(ctx context.Context, tenant, agent, session, toolCallID string, args json.RawMessage) (json.RawMessage, error) {
	if toolDisabled(ctx, "tool_search") {
		return nil, errors.New("tool_search is disabled for this run")
	}
	var query toolDiscoveryQuery
	if err := json.Unmarshal(args, &query); err != nil {
		return nil, fmt.Errorf("invalid tool search arguments: %w", err)
	}
	catalog, err := h.cachedAgentToolCatalog(ctx, tenant, agent)
	if err != nil {
		return nil, err
	}
	if session != "" {
		sess, err := h.store.GetSession(ctx, tenant, agent, session)
		if err != nil {
			return nil, err
		}
		catalog = sessionToolCatalog(ctx, sess, catalog)
	}
	return builtinJSON(discoverTools(catalog.Tools, disabledToolsFromContext(ctx), query))
}

func (h *handler) runToolExecute(ctx context.Context, tenant, agent, session, toolCallID string, args json.RawMessage) (json.RawMessage, error) {
	if err := validateToolArguments(toolExecuteDefinition(), args); err != nil {
		return nil, err
	}
	var call struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(args, &call); err != nil {
		return nil, fmt.Errorf("invalid tool execution arguments: %w", err)
	}
	if call.Name == "tool_execute" || call.Name == "codemode" {
		return nil, errors.New("tool_execute cannot start tool_execute or codemode")
	}
	if len(call.Arguments) == 0 {
		call.Arguments = json.RawMessage(`{}`)
	}
	return h.runCodemodeCall(ctx, tenant, agent, session, toolCallID+"/execute", call.Name, call.Arguments)
}

type cachedLoaded struct {
	tools map[string]bool
	at    time.Time
}

func (h *handler) loadedToolsMemoryKey(tenant, agent, session string) string {
	return tenant + "/" + agent + "/" + session
}

func (h *handler) loadedToolsRedisKey(tenant, agent, session string) string {
	return "zakura:toolsloaded:" + tenant + ":" + agent + ":" + session
}

func (h *handler) storeLoadedToolsCache(memKey string, tools map[string]bool) {
	h.loadedToolMu.Lock()
	if h.loadedToolCache == nil {
		h.loadedToolCache = map[string]cachedLoaded{}
	}
	h.loadedToolCache[memKey] = cachedLoaded{tools: tools, at: h.store.now()}
	h.loadedToolMu.Unlock()
}

func (h *handler) sessionLoadedTools(ctx context.Context, tenant, agent, session string) map[string]bool {
	out := map[string]bool{}
	if session == "" {
		return out
	}
	memKey := h.loadedToolsMemoryKey(tenant, agent, session)
	h.loadedToolMu.Lock()
	if h.loadedToolCache != nil {
		if entry, ok := h.loadedToolCache[memKey]; ok && h.store.now().Sub(entry.at) < 5*time.Second {
			cached := entry.tools
			h.loadedToolMu.Unlock()
			return cached
		}
	}
	h.loadedToolMu.Unlock()
	redisKey := h.loadedToolsRedisKey(tenant, agent, session)
	if h.deps.Redis != nil && h.deps.Redis.Enabled() {
		if raw, ok := h.deps.Redis.Get(ctx, redisKey); ok {
			var names []string
			if json.Unmarshal(raw, &names) == nil {
				for _, name := range names {
					if name != "" {
						out[name] = true
					}
				}
				h.storeLoadedToolsCache(memKey, out)
				return out
			}
		}
	}
	var rows []struct {
		PayloadJSON string `gorm:"column:payload_json"`
	}
	if err := h.deps.Gorm.WithContext(ctx).Table("cloud_agent_events").Select("payload_json").Where("session_id=? AND type='tools_loaded'", session).Order("seq").Find(&rows).Error; err != nil {
		return out
	}
	for _, row := range rows {
		var payload struct {
			Tools []string `json:"tools"`
		}
		if json.Unmarshal([]byte(row.PayloadJSON), &payload) != nil {
			continue
		}
		for _, name := range payload.Tools {
			if name != "" {
				out[name] = true
			}
		}
	}
	if h.deps.Redis != nil && h.deps.Redis.Enabled() {
		names := make([]string, 0, len(out))
		for name := range out {
			names = append(names, name)
		}
		if raw, err := json.Marshal(names); err == nil {
			h.deps.Redis.Set(ctx, redisKey, raw, 10*time.Second)
		}
	}
	h.storeLoadedToolsCache(memKey, out)
	return out
}

func (h *handler) persistSessionLoadedTools(ctx context.Context, tenant, agent, session string, names []string) error {
	if len(names) == 0 {
		return nil
	}
	_, err := h.store.AppendEvent(ctx, tenant, agent, session, "tools_loaded", nil, map[string]any{"tools": names})
	if err != nil {
		return err
	}
	h.invalidateSessionLoadedTools(tenant, agent, session)
	return nil
}

func (h *handler) invalidateSessionLoadedTools(tenant, agent, session string) {
	if session == "" {
		return
	}
	memKey := h.loadedToolsMemoryKey(tenant, agent, session)
	h.loadedToolMu.Lock()
	if h.loadedToolCache != nil {
		delete(h.loadedToolCache, memKey)
	}
	h.loadedToolMu.Unlock()
	if h.deps.Redis != nil && h.deps.Redis.Enabled() {
		h.deps.Redis.Del(h.deps.RunContext(), h.loadedToolsRedisKey(tenant, agent, session))
	}
}

func (h *handler) runCatalogMCPTool(ctx context.Context, tenant, agent, name string, args json.RawMessage) (json.RawMessage, error) {
	catalog, err := h.cachedAgentToolCatalog(ctx, tenant, agent)
	if err != nil {
		return nil, err
	}
	for _, tool := range catalog.Tools {
		if tool.Kind != "mcp" || tool.Name != name {
			continue
		}
		inst, err := h.getMCPInstance(ctx, tenant, tool.InstanceID)
		if err != nil {
			return nil, err
		}
		result, err := h.runAgentMCPCall(ctx, tenant, agent, inst, "tools/call", map[string]any{"name": tool.LocalName, "arguments": json.RawMessage(args)})
		if err != nil {
			return nil, err
		}
		return h.capToolResultJSON(ctx, tenant, agent, qualifyMCPToolResultResources(inst.ID, result), sanitizeToolName(tool.LocalName)), nil
	}
	return nil, fmt.Errorf("unknown tool %q", name)
}
