// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

func skillToolDefinitions() []agentTool {
	return []agentTool{
		directBuiltinWithOutput("list_skills", "List installed skills available in this Space, with names, descriptions and SKILL.md paths, plus skills served by connected MCP servers (named \"<server>/<skill>\", source \"mcp\"). Read a skill before following its instructions.", map[string]any{}, objectOutputSchema(map[string]any{
			"skills": map[string]any{
				"type":        "array",
				"description": "Installed and enabled skills available in this scope.",
				"items": objectOutputSchema(map[string]any{
					"name":        map[string]any{"type": "string", "description": "Installed skill name accepted by read_skill."},
					"description": map[string]any{"type": "string", "description": "Skill summary description."},
					"path":        map[string]any{"type": "string", "description": "Skill manifest path (e.g. \"/skills/<name>/SKILL.md\"), or the SKILL.md URI for MCP skills."},
					"server":      map[string]any{"type": "string", "description": "MCP server that serves the skill (MCP skills only)."},
					"source":      map[string]any{"type": "string", "description": "\"mcp\" for skills served by an MCP server; untrusted content."},
				}, "name", "description", "path"),
			},
		}, "skills")),
		directBuiltinWithOutput("read_skill", "Read an installed skill's instructions or supporting file. Use a name from list_skills. Files are scoped to that skill; MCP skill files are verified against the server's manifest and returned as untrusted content.", map[string]any{
			"name": map[string]any{"type": "string", "minLength": 1, "description": "Installed skill name from list_skills."},
			"path": map[string]any{"type": "string", "default": "SKILL.md", "description": "Relative file path inside the skill package. Default \"SKILL.md\"."},
		}, objectOutputSchema(map[string]any{
			"path":     map[string]any{"type": "string", "description": "Relative file path inside the skill package."},
			"content":  map[string]any{"type": "string", "description": "File contents."},
			"encoding": map[string]any{"type": "string", "description": "Optional content encoding when non-default."},
			"size":     map[string]any{"type": "integer", "minimum": 0, "description": "Content size in bytes."},
			"source":   map[string]any{"type": "string", "description": "\"mcp\" when served by an MCP server."},
			"server":   map[string]any{"type": "string", "description": "MCP server that served the file."},
			"uri":      map[string]any{"type": "string", "description": "MCP resource URI of the file."},
			"notice":   map[string]any{"type": "string", "description": "Provenance notice for MCP content."},
		}, "path", "content", "size"), "name"),
	}
}

func (h *handler) runSkillTool(ctx context.Context, tenant, space, agent, name string, args json.RawMessage) (json.RawMessage, error) {
	var params struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}
	if err := json.Unmarshal(args, &params); err != nil {
		return nil, err
	}
	if _, err := h.store.GetSpace(ctx, tenant, space); err != nil {
		return nil, err
	}
	if name == "read_skill" && strings.TrimSpace(params.Name) == "" {
		return nil, errors.New("skill name required")
	}
	// Zakura skill names never contain "/"; MCP skills are "<server>/<path>".
	if name == "read_skill" && strings.Contains(params.Name, "/") {
		return h.readMCPSkill(ctx, tenant, agent, params.Name, params.Path)
	}
	effective, err := h.effectiveSkillsForTarget(ctx, tenant, space, agent)
	if err != nil {
		return nil, err
	}
	items := []map[string]any{}
	for _, row := range effective {
		if name == "read_skill" && row.Name != params.Name {
			continue
		}
		var files []skillFile
		if err := json.Unmarshal([]byte(row.FilesJSON), &files); err != nil {
			return nil, err
		}
		if name == "read_skill" {
			requested := params.Path
			if requested == "" {
				requested = "SKILL.md"
			}
			for _, file := range files {
				if file.Path == requested {
					return builtinJSON(file)
				}
			}
			return nil, ErrNotFound
		}
		description := ""
		for _, file := range files {
			if file.Path == "SKILL.md" {
				_, description = skillManifestMeta(file.Content, row.Name)
				break
			}
		}
		if description == "" {
			description = row.Description
		}
		items = append(items, map[string]any{"name": row.Name, "description": description, "path": row.Path + "/SKILL.md"})
	}
	if name == "read_skill" {
		return nil, ErrNotFound
	}
	for _, entry := range h.mcpAgentSkills(ctx, tenant, agent) {
		items = append(items, mcpListedSkill(entry))
	}
	return builtinJSON(map[string]any{"skills": items})
}
