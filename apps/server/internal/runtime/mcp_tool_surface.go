// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

func mcpDiscoveryCatalog(exposed []exposedMCPTool) agentCatalog {
	catalog := agentCatalog{}
	for _, item := range exposed {
		cfg := map[string]any{}
		_ = json.Unmarshal(item.Instance.Config, &cfg)
		description, _ := item.Tool["description"].(string)
		schema, _ := item.Tool["inputSchema"].(map[string]any)
		outputSchema, _ := item.Tool["outputSchema"].(map[string]any)
		serverDescription, _ := cfg["description"].(string)
		catalog.Tools = append(catalog.Tools, agentTool{
			Name: mcpToolModelName(item.Instance.Ref, item.Instance.Name, item.LocalName),
			Kind: "mcp", InstanceID: item.Instance.ID, LocalName: item.LocalName,
			Description: description, InputSchema: normalizeToolSchema(schema), OutputSchema: normalizeOutputSchema(outputSchema),
			Title: mcpToolTitle(item.Tool), Annotations: mcpToolAnnotations(item.Tool), Icons: mcpToolIcons(item.Tool),
			Exposure:   toolExposureOf(cfg, item.LocalName),
			ServerName: item.Instance.Name, ServerRef: item.Instance.Ref, ServerDescription: serverDescription,
		})
	}
	return catalog
}

func mcpListedTool(tool agentTool) map[string]any {
	schema := normalizeToolSchema(tool.InputSchema)
	out := map[string]any{"name": tool.Name, "description": tool.Description, "inputSchema": schema}
	if outputSchema := normalizeOutputSchema(tool.OutputSchema); len(outputSchema) > 0 {
		out["outputSchema"] = outputSchema
	}
	if tool.Title != "" {
		out["title"] = tool.Title
	}
	if len(tool.Annotations) > 0 {
		out["annotations"] = tool.Annotations
	}
	if len(tool.Icons) > 0 {
		out["icons"] = tool.Icons
	}
	return out
}

// mcpToolEventMeta adds an MCP tool's display metadata to a tool_call_start
// payload. Built-in tools and absent fields add nothing.
func mcpToolEventMeta(payload map[string]any, tool agentTool) map[string]any {
	if tool.Kind != "mcp" {
		return payload
	}
	if tool.Title != "" {
		payload["title"] = tool.Title
	}
	if len(tool.Annotations) > 0 {
		payload["annotations"] = tool.Annotations
	}
	if len(tool.Icons) > 0 {
		payload["icons"] = tool.Icons
	}
	if ref := mcpToolAppRef(tool); ref != nil {
		payload["mcpApp"] = ref
	}
	return payload
}

// mcpToolTitle prefers the top-level title (2025-06-18+) over the older
// annotations.title.
func mcpToolTitle(tool map[string]any) string {
	if title, _ := tool["title"].(string); strings.TrimSpace(title) != "" {
		return strings.TrimSpace(title)
	}
	annotations, _ := tool["annotations"].(map[string]any)
	title, _ := annotations["title"].(string)
	return strings.TrimSpace(title)
}

// mcpToolAnnotations keeps the spec's behavior hints. They are untrusted
// display hints from the upstream server, never policy input.
func mcpToolAnnotations(tool map[string]any) map[string]any {
	annotations, _ := tool["annotations"].(map[string]any)
	out := map[string]any{}
	for _, key := range []string{"readOnlyHint", "destructiveHint", "idempotentHint", "openWorldHint"} {
		if v, ok := annotations[key].(bool); ok {
			out[key] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// mcpToolIcons keeps icons whose src is https or an image data: URI (SEP-973
// requires clients to reject other schemes), at most 8.
func mcpToolIcons(tool map[string]any) []any {
	icons, _ := tool["icons"].([]any)
	out := []any{}
	for _, raw := range icons {
		icon, _ := raw.(map[string]any)
		src, _ := icon["src"].(string)
		lower := strings.ToLower(strings.TrimSpace(src))
		if len(src) > 64<<10 || !(strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "data:image/")) {
			continue
		}
		clean := map[string]any{"src": src}
		for _, key := range []string{"mimeType", "theme"} {
			if v, ok := icon[key].(string); ok && v != "" {
				clean[key] = v
			}
		}
		if sizes, ok := icon["sizes"].([]any); ok {
			clean["sizes"] = sizes
		}
		out = append(out, clean)
		if len(out) == 8 {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// compactMCPTools is the default tools/list of Zakura's MCP server. Zakura's
// own tools (shell, files, browser, desktop, web, memory, skills, ...) are
// always first-class entries with their schemas, for ACP agents and plain
// Space MCP clients alike: they are few, they are what agents most often
// need, and hiding them behind tool_search made agents conclude they did not
// exist. Third-party MCP tools keep their configured exposure (deferred by
// default) behind tool_search, whose description names those servers.
func compactMCPTools(catalog agentCatalog) []map[string]any {
	search := toolSearchDefinition()
	search.Description = mcpToolSearchDescription(catalog)
	out := []map[string]any{mcpListedTool(search), mcpListedTool(toolExecuteDefinition())}
	for _, tool := range catalog.Tools {
		if tool.Kind == "builtin" && tool.Exposure != "hidden" || tool.Exposure == "direct" {
			out = append(out, mcpListedTool(tool))
		}
	}
	return out
}

// mcpToolSearchDescription says what tool_search finds on this surface: the
// third-party MCP servers whose tools are not listed individually.
func mcpToolSearchDescription(catalog agentCatalog) string {
	servers, seen := []string{}, map[string]bool{}
	for _, tool := range catalog.Tools {
		if tool.Kind != "mcp" || tool.Exposure != "deferred" {
			continue
		}
		name := tool.ServerName
		if name == "" {
			name = tool.ServerRef
		}
		if key := tool.ServerRef + "\x00" + tool.InstanceID; !seen[key] {
			seen[key] = true
			servers = append(servers, name)
		}
	}
	sort.Strings(servers)
	native := mcpNativeToolSummary(catalog)
	var b strings.Builder
	if len(servers) == 0 {
		b.WriteString("Inspect any listed tool's full input and output schema by exact name (names:[...]). No third-party MCP server tools are waiting to be discovered; every available tool is listed directly.")
	} else {
		fmt.Fprintf(&b, "Search the tools of the third-party MCP servers connected here: %s. Their tools are not listed individually: find one by keywords or server, inspect it with includeSchemas:true, then call it with tool_execute({name, arguments}).", strings.Join(servers, ", "))
	}
	if native != "" {
		b.WriteString(" Zakura's own tools are listed directly and called by name, no search needed: " + native + ".")
	}
	if hints := renderServerHints(catalog); hints != "" {
		b.WriteString("\n\n" + hints)
	}
	return b.String()
}

// mcpNativeToolSummary names the families of Zakura tools present.
func mcpNativeToolSummary(catalog agentCatalog) string {
	families := []struct{ label, prefix string }{
		{"shell_exec", "shell_exec"}, {"files (fs_*, apply_patch)", "fs_"}, {"browser (browser_*)", "browser_"},
		{"desktop (computer_*, desktop_info)", "computer_"}, {"web_search/web_fetch", "web_"}, {"memory", "memory_"},
		{"skills", "list_skills"}, {"computers (list_computers)", "list_computers"},
	}
	have := []string{}
	for _, family := range families {
		for _, tool := range catalog.Tools {
			if tool.Kind == "builtin" && tool.Exposure != "hidden" && strings.HasPrefix(tool.Name, family.prefix) {
				have = append(have, family.label)
				break
			}
		}
	}
	return strings.Join(have, ", ")
}

func mcpStructuredResult(value any) map[string]any {
	raw, _ := json.Marshal(value)
	return map[string]any{
		"content":           []map[string]any{{"type": "text", "text": string(raw)}},
		"structuredContent": value,
	}
}

func mcpBuiltinCallResult(raw json.RawMessage) map[string]any {
	var obj map[string]any
	if json.Valid(raw) && json.Unmarshal(raw, &obj) == nil && obj != nil {
		// Screenshots carry their bytes as MCP image content (computer_tool_images.go).
		raw, images := splitToolImage(raw)
		return map[string]any{
			"content":           append([]map[string]any{{"type": "text", "text": string(raw)}}, images...),
			"structuredContent": json.RawMessage(raw),
		}
	}
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": string(raw)}},
	}
}

func (h *handler) callExposedMCPTool(r *http.Request, p httpx.Principal, space string, exposed []exposedMCPTool, name string, args json.RawMessage) (json.RawMessage, error) {
	var object map[string]any
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	if json.Unmarshal(args, &object) != nil || object == nil {
		return nil, errors.New("tool arguments must be a JSON object")
	}
	for _, item := range exposed {
		canonical := mcpToolModelName(item.Instance.Ref, item.Instance.Name, item.LocalName)
		legacy := strings.TrimPrefix(name, "re_")
		if name != canonical && legacy != item.Name && legacy != item.Instance.ID+":"+item.LocalName {
			continue
		}
		schema, _ := item.Tool["inputSchema"].(map[string]any)
		if err := validateToolArguments(agentTool{Name: canonical, InputSchema: schema}, args); err != nil {
			return nil, err
		}
		// Resolve the current binding/config again; discovered names never grant
		// access after a policy change, disable, or unbind.
		inst, err := h.accessibleMCPInstance(r, p, space, item.Instance.ID)
		if err != nil {
			return nil, err
		}
		cfg := map[string]any{}
		_ = json.Unmarshal(inst.Config, &cfg)
		if toolExposureOf(cfg, item.LocalName) == "hidden" {
			return nil, ErrNotFound
		}
		result, err := h.authorizedMCPRPC(r, p, space, inst, "tools/call", map[string]any{"name": item.LocalName, "arguments": json.RawMessage(args)})
		if err != nil {
			return nil, err
		}
		return qualifyMCPToolResultResources(inst.ID, result), nil
	}
	return nil, fmt.Errorf("unknown tool %q; use tool_search to discover available tools", name)
}

// qualifyMCPToolResultResources rewrites resource_link and embedded resource
// URIs in a CallToolResult to gateway URIs, so a client can resources/read
// them through Zakura (reads are authorized again at that point).
func qualifyMCPToolResultResources(instanceID string, raw json.RawMessage) json.RawMessage {
	var result map[string]json.RawMessage
	if json.Unmarshal(raw, &result) != nil {
		return raw
	}
	var content []map[string]any
	if json.Unmarshal(result["content"], &content) != nil {
		return raw
	}
	changed := false
	for _, block := range content {
		switch block["type"] {
		case "resource_link":
			if uri, _ := block["uri"].(string); uri != "" {
				block["uri"] = encodeMCPResourceURI(instanceID, uri)
				changed = true
			}
		case "resource":
			if resource, _ := block["resource"].(map[string]any); resource != nil {
				if uri, _ := resource["uri"].(string); uri != "" {
					resource["uri"] = encodeMCPResourceURI(instanceID, uri)
					changed = true
				}
			}
		}
	}
	if !changed {
		return raw
	}
	result["content"], _ = json.Marshal(content)
	out, err := json.Marshal(result)
	if err != nil {
		return raw
	}
	return out
}
