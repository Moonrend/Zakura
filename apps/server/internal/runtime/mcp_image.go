// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// The route ID is stable across catalog refreshes. Scope and policy checks use
// the same instance identity at discovery and immediately before dispatch.
func (h *handler) appendImageMCPInstances(ctx context.Context, tenant string, policies mcpPolicies, out []mcpInstance) ([]mcpInstance, error) {
	var routes []struct {
		ID    string `gorm:"column:id"`
		Model string `gorm:"column:model"`
		Slug  string `gorm:"column:slug"`
	}
	err := h.deps.Gorm.WithContext(ctx).Table("model_routes AS r").Select("r.id,r.model,r.slug").
		Joins("JOIN model_upstreams u ON u.tenant_id=r.tenant_id AND u.id=r.upstream_id").
		Where("r.tenant_id=? AND r.capability='image' AND r.status='ready' AND u.status='ready'", tenant).
		Where("(r.options_json <> ? OR EXISTS (SELECT 1 FROM upstream_models m WHERE m.tenant_id=r.tenant_id AND m.upstream_id=r.upstream_id AND m.native_model=r.model AND m.capability='image' AND m.status='ready'))", discoveredImageOptions).
		Order("r.slug").Scan(&routes).Error
	if err != nil {
		return out, err
	}
	for _, route := range routes {
		id := "gateway-image-" + route.ID
		if policies.instanceAllowed(id) {
			out = append(out, mcpInstance{ID: id, Ref: "gateway-image-" + route.Slug, Name: route.Model, TenantID: tenant, Status: "ready", Config: json.RawMessage(`{"description":"Image generation"}`), imageRoute: route.ID})
		}
	}
	return out, nil
}

func (h *handler) imageMCPRPC(ctx context.Context, inst mcpInstance, method string, params any) (json.RawMessage, error) {
	switch method {
	case "tools/list":
		schema := map[string]any{"type": "object", "properties": map[string]any{"prompt": map[string]any{"type": "string", "minLength": 1}}, "required": []string{"prompt"}, "additionalProperties": false}
		return builtinJSON(map[string]any{"tools": []any{map[string]any{"name": "generate_image", "description": "Generate an image using " + inst.Name, "inputSchema": schema}}})
	case "resources/list":
		return json.RawMessage(`{"resources":[]}`), nil
	case "resources/templates/list":
		return json.RawMessage(`{"resourceTemplates":[]}`), nil
	case "prompts/list":
		return json.RawMessage(`{"prompts":[]}`), nil
	case "tools/call":
	default:
		return nil, ErrNotFound
	}
	var call struct {
		Name      string
		Arguments struct{ Prompt string }
	}
	if json.Unmarshal(rawJSON(params), &call) != nil || call.Name != "generate_image" || strings.TrimSpace(call.Arguments.Prompt) == "" {
		return nil, errors.New("generate_image requires a prompt")
	}
	g := h.service.gateway
	candidates, err := g.resolveCandidates(ctx, inst.TenantID, "image", inst.imageRoute)
	if err != nil {
		return nil, err
	}
	if len(candidates) != 1 || candidates[0].Route.ID != inst.imageRoute {
		return nil, ErrNotFound
	}
	candidate := candidates[0]
	if candidate.Upstream.Protocol == "codex" {
		return g.codexImage(ctx, inst.TenantID, candidate, call.Arguments.Prompt)
	}
	resp, err := g.doCandidate(ctx, inst.TenantID, "images", rawJSON(map[string]any{"prompt": call.Arguments.Prompt, "n": 1}), candidate.Route, candidate.Upstream)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.Status < 200 || resp.Status >= 300 {
		return nil, fmt.Errorf("image generation returned HTTP %d", resp.Status)
	}
	var images struct {
		Data []struct {
			Base64 string `json:"b64_json"`
			URL    string `json:"url"`
		}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxMCPResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxMCPResponseBytes || json.Unmarshal(body, &images) != nil || len(images.Data) == 0 {
		return nil, errors.New("invalid image generation response")
	}
	image := images.Data[0]
	if image.Base64 != "" {
		return imageMCPResult(image.Base64)
	}
	if image.URL != "" {
		return builtinJSON(map[string]any{"content": []any{map[string]string{"type": "text", "text": image.URL}}})
	}
	return nil, errors.New("image generation returned no image")
}

func imageMCPResult(data string) (json.RawMessage, error) {
	return builtinJSON(map[string]any{"content": []any{map[string]string{"type": "image", "mimeType": "image/png", "data": data}}})
}

// Keep binary output out of the model transcript. External MCP clients get
// the original image block, while Agent runs get a usable workspace path.
func (h *handler) saveAgentImage(ctx context.Context, tenant, agent string, result json.RawMessage) (json.RawMessage, error) {
	var message struct{ Content []struct{ Type, Data string } }
	if err := json.Unmarshal(result, &message); err != nil {
		return nil, err
	}
	if len(message.Content) == 0 || message.Content[0].Type != "image" {
		return result, nil
	}
	image, err := base64.StdEncoding.DecodeString(message.Content[0].Data)
	if err != nil {
		return nil, errors.New("invalid image encoding")
	}
	path := "/generated/image-" + h.store.id() + ".png"
	if _, ok := h.pinnedComputerFiles(ctx); ok {
		_, err = h.writeWorkspaceFile(ctx, tenant, agent, path, image)
	} else {
		remote, selected, resolveErr := h.remoteWorkspace(ctx, tenant, agent)
		if resolveErr != nil {
			return nil, resolveErr
		}
		if selected {
			_, err = remote.write(ctx, path, image)
		} else {
			workspace, resolveErr := h.workspaceFor(ctx, tenant, agent)
			if resolveErr != nil {
				return nil, resolveErr
			}
			_, err = workspace.writeLocal(path, image, false, "", 0600)
		}
	}
	if err != nil {
		return nil, err
	}
	return builtinJSON(map[string]any{"path": path, "mimeType": "image/png"})
}

func (g *Gateway) codexImage(ctx context.Context, tenant string, candidate ModelCandidate, prompt string) (json.RawMessage, error) {
	cfg, err := g.upstreamCredentials(ctx, tenant, candidate.Upstream)
	if err != nil {
		return nil, err
	}
	target, err := g.providerURL(cfg.BaseURL, "/backend-api/codex/responses")
	if err != nil {
		return nil, err
	}
	tool := map[string]string{"type": "image_generation"}
	payload := map[string]any{"model": candidate.Route.Model, "input": []any{map[string]any{"role": "user", "content": []any{map[string]string{"type": "input_text", "text": prompt}}}}, "instructions": "Generate the requested image.", "tools": []any{tool}, "tool_choice": tool, "store": false, "stream": true}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(rawJSON(payload)))
	if err != nil {
		return nil, err
	}
	applyUpstreamHeaders(req, "codex", cfg)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = int((10 * time.Minute).Milliseconds())
	}
	resp, err := clientWithTimeout(g.providerHTTPClient(), timeout).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("Codex image generation returned HTTP %d", resp.StatusCode)
	}
	reader := gwNewSSEReader(io.LimitReader(resp.Body, maxProviderResponse+1))
	for {
		event, err := reader.Next()
		if err != nil {
			return nil, fmt.Errorf("Codex image stream ended before an image: %w", err)
		}
		var frame struct {
			Type string
			Item struct{ Type, Result string }
		}
		if json.Unmarshal([]byte(event.Data), &frame) != nil {
			continue
		}
		switch frame.Type {
		case "response.output_item.done":
			if frame.Item.Type == "image_generation_call" && frame.Item.Result != "" {
				if len(frame.Item.Result) > maxMCPResponseBytes {
					return nil, errors.New("image exceeds MCP response limit")
				}
				return imageMCPResult(frame.Item.Result)
			}
		case "error", "response.failed", "response.completed":
			return nil, errors.New("Codex returned no generated image")
		}
	}
}
