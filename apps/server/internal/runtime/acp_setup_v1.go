// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"path"
	"strings"
	"unicode/utf8"
)

type acpSetupOptions struct {
	Projects []string       `json:"acpAdditionalProjects"`
	Initial  map[string]any `json:"acpInitialOptions"`
	State    struct {
		Config map[string]any `json:"config"`
	} `json:"acpRuntimeState"`
}

func readACPSetup(sess Session) acpSetupOptions {
	var opts acpSetupOptions
	if strings.HasPrefix(sess.ID, acpTaskPrefix) {
		return opts
	}
	_ = json.Unmarshal(sess.Origin, &opts)
	if opts.Initial == nil {
		opts.Initial = opts.State.Config
	}
	return opts
}

// Two of the runner's four verified volume mounts are reserved for the
// primary project and managed home. Recheck ownership on every restoration.
func (h *handler) acpAdditionalRoots(ctx context.Context, tenant, space, primary string, projects []string) ([]string, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	if len(projects) > 2 || primary == "" {
		return nil, errors.New("choose a primary project and up to two additional projects")
	}
	seen := map[string]bool{}
	var dirs []string
	for _, slug := range append([]string{primary}, projects...) {
		if !acpPromptSafeProject.MatchString(slug) || strings.Contains(slug, "..") || slug == "." || seen[slug] {
			return nil, errors.New("invalid additional project")
		}
		var count int64
		if err := h.deps.Gorm.WithContext(ctx).Table("space_projects").Where("tenant_id=? AND space_id=? AND slug=?", tenant, space, slug).Count(&count).Error; err != nil {
			return nil, err
		}
		if count != 1 {
			return nil, ErrNotFound
		}
		seen[slug] = true
		if slug != primary {
			dirs = append(dirs, acpProjectDir(slug))
		}
	}
	return dirs, nil
}

func acpValidConfigValue(opt map[string]any, value any) bool {
	switch v := value.(type) {
	case bool:
		return opt["type"] == "boolean"
	case string:
		if opt["type"] == "select" && v != "" && len(v) <= 1024 {
			for _, option := range flattenACPOptions(opt["options"]) {
				if option.ID == v {
					return true
				}
			}
		}
	}
	return false
}

func (rt *acpLiveRuntime) setupConfigOptions(ctx context.Context, params map[string]any, previous string) {
	if len(rt.initialOptions) == 0 && rt.preferredModel == "" {
		return
	}
	query := map[string]any{"cwd": rt.workingDir}
	if previous != "" && rt.restorable() {
		query["sessionId"] = previous
	}
	if dirs, ok := params["additionalDirectories"]; ok {
		query["additionalDirectories"] = dirs
	}
	var out struct {
		Options []map[string]any `json:"configOptions"`
	}
	q, cancel := context.WithTimeout(ctx, acpRPCShortTimeout)
	defer cancel()
	if rt.call(q, "session/options", query, &out) != nil {
		return
	}
	entries := []any{}
	seen := map[string]bool{}
	sent := map[string]any{}
	for _, opt := range out.Options {
		id, cat := acpText(opt["id"]), acpText(opt["category"])
		if id == "" {
			continue
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		value := rt.initialOptions[id]
		if value == nil && cat != "" && sent[cat] == nil {
			value = rt.initialOptions[cat]
		}
		if value == nil && sent[cat] != nil {
			continue
		}
		if cat == "model" && value == nil && rt.preferredModel != "" {
			value = rt.preferredModel
		}
		if cat == "thought_level" && value == nil {
			value = rt.initialOptions["reasoning"]
		}
		if (cat == "mode" || id == "mode") && rt.checkApprovalModePatch(ctx, map[string]any{"modeId": value}) != nil {
			continue
		}
		if !acpValidConfigValue(opt, value) {
			continue
		}
		e := map[string]any{"configId": id, "value": value}
		if opt["type"] == "boolean" {
			e["type"] = "boolean"
		}
		entries = append(entries, e)
		sent[id] = value
		if cat != "" {
			sent[cat] = value
		}
	}
	if len(entries) > 0 {
		params["configOptions"] = entries
		rt.mu.Lock()
		rt.state["initialConfig"] = sent
		rt.mu.Unlock()
	}
}

type acpAttachmentsKey struct{}

func (rt *acpLiveRuntime) attachmentBlocks(ctx context.Context) []any {
	raw, _ := ctx.Value(acpAttachmentsKey{}).(json.RawMessage)
	var list any
	if strings.HasPrefix(rt.sid, acpTaskPrefix) || json.Unmarshal(raw, &list) != nil {
		return nil
	}
	rt.mu.Lock()
	caps, _ := rt.state["promptCapabilities"].(map[string]any)
	rt.mu.Unlock()
	var out []any
	budget := attachmentImageMaxBytes
	for _, a := range parseChatAttachments(list) {
		// Only uploaded files or files in the explicitly granted project set.
		rel := strings.TrimPrefix(strings.TrimPrefix(a.Path, "/workspace/"), "/")
		target, err := acpWorkspacePath("/workspace/" + rel)
		if err != nil || rel != path.Clean(rel) || strings.Contains(rel, "\\") || strings.HasPrefix(rel, ".zakura/") || strings.HasPrefix(rel, "/") {
			continue
		}
		accessible := insideACPRoots(target, rt.workingDir, rt.additionalDirectories)
		upload := strings.HasPrefix(rel, "uploads/") && path.Dir(rel) == "uploads" && a.ID != "" && strings.HasPrefix(path.Base(rel), a.ID+"-")
		if !upload && !accessible {
			continue
		}
		uri := (&url.URL{Scheme: "file", Path: target}).String()
		kind := "resource"
		capability := "embeddedContext"
		mime := strings.ToLower(a.Mime)
		if strings.HasPrefix(mime, "image/") || a.Kind == "image" {
			kind, capability = "image", "image"
		} else if strings.HasPrefix(mime, "audio/") {
			kind, capability = "audio", "audio"
		}
		if caps[capability] == true && budget > 0 && a.Size <= int64(budget) {
			data, _, err := rt.workspaceRemote().read(ctx, "/"+rel, int64(budget+1))
			if err == nil && len(data) <= budget {
				budget -= len(data)
				if kind == "resource" {
					res := map[string]any{"uri": uri, "mimeType": a.Mime}
					if utf8.Valid(data) && !strings.ContainsRune(string(data), 0) {
						res["text"] = string(data)
					} else {
						res["blob"] = base64.StdEncoding.EncodeToString(data)
					}
					out = append(out, map[string]any{"type": "resource", "resource": res})
				} else {
					out = append(out, map[string]any{"type": kind, "data": base64.StdEncoding.EncodeToString(data), "mimeType": a.Mime})
				}
				continue
			}
		}
		if accessible {
			out = append(out, map[string]any{"type": "resource_link", "uri": uri, "name": a.Name, "mimeType": a.Mime})
		} else {
			out = append(out, map[string]any{"type": "text", "text": "Attachment unavailable in this project: " + a.Name})
		}
	}
	return out
}
