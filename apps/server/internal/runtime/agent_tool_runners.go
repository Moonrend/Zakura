// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/computers"
)

const (
	agentFSReadDefaultBytes = 65536
	agentFSReadMaxBytes     = 262144
	agentShellDefaultMS     = 60000
	agentShellMaxMS         = 300000
	agentShellMinMS         = 1000
)

func builtinStringArg(args map[string]any, key string) string {
	value, _ := args[key].(string)
	return value
}

func builtinIntArg(args map[string]any, key string, fallback int) int {
	switch value := args[key].(type) {
	case float64:
		return int(value)
	case json.Number:
		if n, err := value.Int64(); err == nil {
			return int(n)
		}
	}
	return fallback
}

func builtinJSON(out any) (json.RawMessage, error) {
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return raw, nil
}

// fsReadWindow resolves the bounded line window an fs_read call asks for.
func fsReadWindow(args map[string]any) (offset, limit int) {
	offset = builtinIntArg(args, "offset", 0)
	if offset < 0 {
		offset = 0
	}
	limit = builtinIntArg(args, "limit", agentFSReadDefaultBytes)
	if limit < 1 {
		limit = agentFSReadDefaultBytes
	}
	if limit > agentFSReadMaxBytes {
		limit = agentFSReadMaxBytes
	}
	return offset, limit
}

// fsReadContent slices raw file bytes into the fs_read result shape: whole lines
// from offset, truncated at the byte limit on a line boundary.
func fsReadContent(resolved string, raw []byte, offset, limit int) (json.RawMessage, error) {
	lines := strings.Split(string(raw), "\n")
	if offset > 0 {
		if offset >= len(lines) {
			lines = nil
		} else {
			lines = lines[offset:]
		}
	}
	content := strings.Join(lines, "\n")
	if len(content) > limit {
		content = content[:limit]
		if idx := strings.LastIndexByte(content, '\n'); idx >= 0 {
			content = content[:idx]
		}
	}
	return builtinJSON(map[string]any{"path": resolved, "content": content, "size": len(content)})
}

// pinnedComputerFiles reports the provider file transport for a run pinned to a
// files-capable E2B, SSH or Railway computer. Those channels do not run through
// the legacy runner workspace, so they are handled before remoteWorkspace.
func (h *handler) pinnedComputerFiles(ctx context.Context) (*resolvedExecution, bool) {
	exec := pinnedExecution(ctx)
	if exec == nil || exec.legacy || !exec.computer.Has(computers.Files) {
		return nil, false
	}
	switch exec.computer.Provider {
	case computers.E2B, computers.SSH, computers.Railway:
		return exec, true
	}
	return nil, false
}

func (h *handler) computerFiles(ctx context.Context, exec *resolvedExecution, op string, args map[string]any) (json.RawMessage, error) {
	if exec.computer.Provider == computers.E2B {
		return h.e2bComputerFiles(ctx, exec, op, args)
	}
	return h.computerSSHFiles(ctx, exec, op, args)
}

// writeWorkspaceFile writes data to a workspace path through whichever transport
// this run is pinned to and returns the resolved path. It is the shared write
// used by fs_write and apply_patch.
func (h *handler) writeWorkspaceFile(ctx context.Context, tenant, agent, target string, data []byte) (string, error) {
	if exec, ok := h.pinnedComputerFiles(ctx); ok {
		out, err := h.computerFiles(ctx, exec, "write", map[string]any{"path": target, "content": string(data)})
		if err != nil {
			return "", err
		}
		var result struct {
			Path string `json:"path"`
		}
		_ = json.Unmarshal(out, &result)
		if result.Path != "" {
			return result.Path, nil
		}
		return target, nil
	}
	remote, selected, err := h.remoteWorkspace(ctx, tenant, agent)
	if err != nil {
		return "", err
	}
	if !selected {
		return "", errors.New("no runtime node bound to this space")
	}
	result, err := remote.write(ctx, target, data)
	if err != nil {
		return "", err
	}
	resolved := target
	if value, ok := result["path"].(string); ok && value != "" {
		resolved = value
	}
	return resolved, nil
}

func (h *handler) runBuiltinTool(ctx context.Context, tenant, agent, name string, args json.RawMessage) (json.RawMessage, error) {
	parsed := map[string]any{}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &parsed); err != nil {
			return nil, fmt.Errorf("invalid tool arguments: %w", err)
		}
	}
	if parsed == nil {
		parsed = map[string]any{}
	}
	switch name {
	case "memory_search":
		return h.runMemorySearch(ctx, tenant, agent, parsed)
	case "memory_remember":
		return h.runMemoryRemember(ctx, tenant, agent, parsed)
	case "fs_list":
		return h.runFSList(ctx, tenant, agent, parsed)
	case "fs_read":
		return h.runFSRead(ctx, tenant, agent, parsed)
	case "fs_write":
		return h.runFSWrite(ctx, tenant, agent, parsed)
	case "shell_exec":
		return h.runShellExec(ctx, tenant, agent, parsed)
	case "list_sessions", "search_sessions", "get_messages", "import_session",
		"list_routines", "create_routine", "update_routine", "pause_routine", "delete_routine", "run_routine",
		"list_automation_runs", "delegate_agent", "apply_patch":
		return h.runBuiltinToolSessions(ctx, tenant, agent, name, parsed)
	case "computer_screenshot", "computer_click", "computer_type", "computer_key", "desktop_info":
		return h.runBuiltinToolDesktop(ctx, tenant, agent, name, parsed)
	case "browser_open", "browser_snapshot", "browser_click", "browser_type", "browser_back", "browser_screenshot":
		return h.runBuiltinToolBrowser(ctx, tenant, agent, name, args)
	case "web_search":
		return h.runWebSearch(ctx, tenant, agent, args)
	case "web_fetch":
		return h.runWebFetch(ctx, tenant, agent, args)
	case "list_mcp_resources", "list_mcp_resource_templates", "read_mcp_resource":
		return h.runBuiltinToolResources(ctx, tenant, agent, name, parsed)
	default:
		return nil, fmt.Errorf("unknown builtin tool %q", name)
	}
}

func (h *handler) runBuiltinToolForSession(ctx context.Context, tenant, agent, session, toolCallID, name string, args json.RawMessage) (json.RawMessage, error) {
	switch name {
	case "space_bots":
		return h.runSpaceBots(ctx, tenant, agent, session, args, toolCallID)
	case "get_messages":
		return h.runGetMessages(ctx, tenant, agent, session, args)
	case "delegate_agent":
		return h.runDelegateAgent(ctx, tenant, agent, session, toolCallID, args)
	case "acp_agents":
		return h.runACPAgentsTool(ctx, tenant, agent, session, args)
	}
	return h.runBuiltinTool(ctx, tenant, agent, name, args)
}

func (h *handler) runMemorySearch(ctx context.Context, tenant, agent string, args map[string]any) (json.RawMessage, error) {
	record, err := h.store.GetAgent(ctx, tenant, agent)
	if err != nil {
		return nil, err
	}
	if !effectiveAgentMemoryEnabled(ctx, h.store, tenant, record) {
		return nil, errors.New("memory is not enabled for this agent")
	}
	limit := builtinIntArg(args, "limit", 8)
	if limit < 1 || limit > 50 {
		limit = 8
	}
	query := builtinStringArg(args, "query")
	layer := strings.TrimSpace(builtinStringArg(args, "layer"))
	scopeArg := strings.TrimSpace(builtinStringArg(args, "scope"))
	groupID := strings.TrimSpace(builtinStringArg(args, "group_id"))
	turnScope := memoryTurnScopeFromContext(ctx)

	opts := memoryRecallOptions{
		Query:     query,
		Layer:     layer,
		ScopeKind: turnScope.ScopeKind,
		ScopeID:   turnScope.ScopeID,
		UserID:    turnScope.UserID,
		Limit:     limit,
		Reinforce: true,
	}
	if scopeArg != "" && scopeArg != "all" {
		opts.ScopeKind = scopeArg
		opts.StrictScope = true
	}
	if groupID != "" {
		opts.ScopeKind = "group"
		opts.ScopeID = groupID
		opts.StrictScope = true
	}

	merged, err := h.recallMemoriesHybrid(ctx, tenant, agent, opts)
	if err != nil {
		return nil, err
	}
	results := make([]map[string]any, 0, len(merged))
	for _, hit := range merged {
		entry := map[string]any{
			"id":         hit.Memory.ID,
			"content":    hit.Memory.Content,
			"layer":      hit.Memory.Layer,
			"pinned":     hit.Memory.Pinned,
			"importance": hit.Memory.Importance,
			"createdAt":  hit.Memory.CreatedAt,
		}
		if hit.Memory.ScopeKind != "" && hit.Memory.ScopeKind != "global" {
			entry["scope"] = hit.Memory.ScopeKind
		}
		if hit.Memory.ScopeID != nil && *hit.Memory.ScopeID != "" {
			entry["scopeId"] = *hit.Memory.ScopeID
		}
		if len(hit.Memory.Tags) > 0 && string(hit.Memory.Tags) != "null" {
			entry["tags"] = json.RawMessage(hit.Memory.Tags)
		}
		if len(hit.Memory.Metadata) > 0 && string(hit.Memory.Metadata) != "{}" && string(hit.Memory.Metadata) != "null" {
			entry["metadata"] = json.RawMessage(hit.Memory.Metadata)
		}
		if hit.Semantic {
			entry["score"] = memoryScoreValue(hit.Score)
		}
		results = append(results, entry)
	}
	return builtinJSON(map[string]any{"results": results})
}

func (h *handler) runMemoryRemember(ctx context.Context, tenant, agent string, args map[string]any) (json.RawMessage, error) {
	agentRecord, err := h.store.GetAgent(ctx, tenant, agent)
	if err != nil {
		return nil, err
	}
	if !effectiveAgentMemoryEnabled(ctx, h.store, tenant, agentRecord) {
		return nil, errors.New("memory is not enabled for this agent")
	}
	content := builtinStringArg(args, "content")
	if strings.TrimSpace(content) == "" {
		return nil, errors.New("content is required")
	}
	layer := strings.TrimSpace(builtinStringArg(args, "layer"))
	switch layer {
	case "fact", "preference", "episode", "social", "core", "note":
	default:
		layer = "note"
	}
	importance := strings.TrimSpace(builtinStringArg(args, "importance"))
	if importance == "" {
		if n := builtinIntArg(args, "importance", 0); n >= 1 && n <= 5 {
			importance = strconv.Itoa(n)
		}
	}
	switch importance {
	case "1", "2", "3", "4", "5":
	default:
		importance = "3"
	}
	pinned, _ := args["pinned"].(bool)
	title := strings.TrimSpace(builtinStringArg(args, "title"))
	tags := []string{layer}
	if title != "" {
		tags = append(tags, title)
	}
	if rawTags, ok := args["tags"].([]any); ok {
		for _, t := range rawTags {
			if s, ok := t.(string); ok && strings.TrimSpace(s) != "" && len(tags) < 8 {
				tags = append(tags, strings.TrimSpace(s))
			}
		}
	}
	encodedTags, err := json.Marshal(tags)
	if err != nil {
		return nil, err
	}
	turnScope := memoryTurnScopeFromContext(ctx)
	scopeKind := turnScope.ScopeKind
	if scopeKind == "" {
		scopeKind = "global"
	}
	var scopeID *string
	if turnScope.ScopeID != "" {
		sid := turnScope.ScopeID
		scopeID = &sid
	}
	var userID *string
	if scopeKind == "dm" && turnScope.UserID != "" {
		uid := turnScope.UserID
		userID = &uid
	}
	meta := map[string]any{}
	if turnScope.ScopeKind != "" {
		meta["channel"] = turnScope.ScopeKind
	}
	if turnScope.GroupName != "" {
		meta["groupName"] = turnScope.GroupName
	}
	if title != "" {
		meta["title"] = title
	}
	record, err := h.upsertConsolidatedMemory(ctx, tenant, agent, Memory{
		Content:    content,
		Source:     "agent",
		Layer:      layer,
		Importance: importance,
		Pinned:     pinned,
		UserID:     userID,
		ScopeKind:  scopeKind,
		ScopeID:    scopeID,
		Tags:       json.RawMessage(encodedTags),
		Metadata:   raw(meta),
	})
	if err != nil {
		return nil, err
	}
	return builtinJSON(map[string]any{"id": record.ID, "layer": record.Layer, "stored": true})
}

func (h *handler) runFSList(ctx context.Context, tenant, agent string, args map[string]any) (json.RawMessage, error) {
	if exec, ok := h.pinnedComputerFiles(ctx); ok {
		return h.computerFiles(ctx, exec, "list", args)
	}
	remote, selected, err := h.remoteWorkspace(ctx, tenant, agent)
	if err != nil {
		return nil, err
	}
	if !selected {
		return nil, errors.New("no runtime node bound to this space")
	}
	target := builtinStringArg(args, "path")
	if target == "" {
		target = "."
	}
	resolved, entries, err := remote.list(ctx, target)
	if err != nil {
		return nil, err
	}
	if entries == nil {
		entries = []runnerFSEntry{}
	}
	return builtinJSON(map[string]any{"path": resolved, "entries": entries})
}

func (h *handler) runFSRead(ctx context.Context, tenant, agent string, args map[string]any) (json.RawMessage, error) {
	target := builtinStringArg(args, "path")
	if strings.TrimSpace(target) == "" {
		return nil, errors.New("path is required")
	}
	if exec, ok := h.pinnedComputerFiles(ctx); ok {
		return h.computerFiles(ctx, exec, "read", args)
	}
	offset, limit := fsReadWindow(args)
	remote, selected, err := h.remoteWorkspace(ctx, tenant, agent)
	if err != nil {
		return nil, err
	}
	if !selected {
		return nil, errors.New("no runtime node bound to this space")
	}
	raw, meta, err := remote.read(ctx, target, agentFSReadMaxBytes)
	if err != nil {
		return nil, err
	}
	resolved := target
	if value, ok := meta["path"].(string); ok && value != "" {
		resolved = value
	}
	return fsReadContent(resolved, raw, offset, limit)
}

func (h *handler) runFSWrite(ctx context.Context, tenant, agent string, args map[string]any) (json.RawMessage, error) {
	target := builtinStringArg(args, "path")
	if strings.TrimSpace(target) == "" {
		return nil, errors.New("path is required")
	}
	resolved, err := h.writeWorkspaceFile(ctx, tenant, agent, target, []byte(builtinStringArg(args, "content")))
	if err != nil {
		return nil, err
	}
	return builtinJSON(map[string]any{"path": resolved, "written": true})
}

func (h *handler) runShellExec(ctx context.Context, tenant, agent string, args map[string]any) (json.RawMessage, error) {
	if value, exists := args["execution_mode"]; exists {
		mode, ok := value.(string)
		if !ok || (mode != "host" && mode != "sandbox") {
			return nil, errors.New("execution_mode must be host or sandbox")
		}
	}
	command := builtinStringArg(args, "command")
	if strings.TrimSpace(command) == "" {
		return nil, errors.New("command is required")
	}
	timeoutMS := builtinIntArg(args, "timeout_ms", agentShellDefaultMS)
	if timeoutMS < agentShellMinMS {
		timeoutMS = agentShellMinMS
	}
	if timeoutMS > agentShellMaxMS {
		timeoutMS = agentShellMaxMS
	}
	callCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMS)*time.Millisecond+sandboxTransportGrace)
	defer cancel()
	result, err := h.runtimeExecWithModeTimeout(callCtx, tenant, agent, builtinStringArg(args, "execution_mode"), int64(timeoutMS), "bash", "-lc", command)
	if result == nil {
		if err != nil {
			return nil, err
		}
		result = map[string]any{}
	} else if err != nil && result["exitCode"] == nil {
		return nil, err
	}
	stdout, _ := result["stdout"].(string)
	stderr, _ := result["stderr"].(string)
	serverTruncated := len(stdout) > toolOutputMaxBytes || len(stderr) > toolOutputMaxBytes
	if result["executionMode"] == "sandbox" {
		// Decide from the actual result, including operator-enforced sandboxing.
		// This path must never spill output through host filesystem RPCs.
		stdout = boundedToolTextPreview(stdout)
		stderr = boundedToolTextPreview(stderr)
	} else {
		stdout, _ = h.truncateToolText(ctx, tenant, agent, stdout, "shell")
		stderr, _ = h.truncateToolText(ctx, tenant, agent, stderr, "shell")
	}
	runnerTruncated, _ := result["truncated"].(bool)
	return builtinJSON(map[string]any{
		"stdout":                  stdout,
		"stderr":                  stderr,
		"exitCode":                result["exitCode"],
		"executionMode":           result["executionMode"],
		"isolated":                result["isolated"],
		"restrictedPolicyApplied": result["restrictedPolicyApplied"],
		"timedOut":                result["timedOut"],
		"cancelled":               result["cancelled"],
		"truncated":               runnerTruncated || serverTruncated,
	})
}
