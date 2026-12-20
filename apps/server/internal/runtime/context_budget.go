// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode"
)

type contextBudget struct {
	Window, Output, MaxOutput, Reserve, Trigger, Target int
	OutputKnown, Reasoning                              bool
}

func (s *Service) turnModel(ctx context.Context, tenant string, agent Agent, space Space, sess Session) (string, error) {
	cloud, base := parseCloudConfig(agent.Config), parseCloudConfig(space.Config)
	model, route := base.Model, base.ModelRouteID
	if cloud.ModelRouteID != "" || cloud.Model != "" {
		model, route = cloud.Model, cloud.ModelRouteID
	}
	if sess.Model != nil && *sess.Model != "" {
		model, route = *sess.Model, ""
	}
	if sess.ModelRouteID != nil && *sess.ModelRouteID != "" {
		route = *sess.ModelRouteID
	}
	if route != "" {
		routes, err := s.store.ListRoutes(ctx, tenant, "chat")
		if err != nil {
			return "", err
		}
		for _, r := range routes {
			if r.ID == route && r.Status == "ready" {
				return r.ID, nil
			}
		}
		return "", errors.New("selected model route is unavailable")
	}
	return model, nil
}

func (s *Service) contextPolicy(ctx context.Context, tenant, model string) (contextBudget, error) {
	candidates, err := s.gateway.resolveCandidates(ctx, tenant, "chat", model)
	if err != nil {
		return contextBudget{}, err
	}
	window, output, maxKnownOutput := 0, 0, 0
	anyReasoning := looksLikeReasoningModel(model)
	for _, c := range candidates {
		var row struct {
			MetaJSON    string `gorm:"column:meta_json"`
			OptionsJSON string `gorm:"column:options_json"`
		}
		err = s.store.deps.Gorm.WithContext(ctx).Table("upstream_models").Select("meta_json, options_json").Where("tenant_id=? AND upstream_id=? AND (native_model=? OR canonical_model=?) AND capability='chat'", tenant, c.Route.UpstreamID, c.Route.Model, c.Route.Model).Limit(1).Scan(&row).Error
		if err != nil {
			return contextBudget{}, err
		}
		meta := gatewayModelMetadata(c.Route, row.MetaJSON, row.OptionsJSON)
		w, o := gwInt(meta["contextLimit"]), gwInt(meta["outputLimit"])
		isReasoning, _ := meta["reasoning"].(bool)
		if isReasoning || looksLikeReasoningModel(c.Route.Model) {
			anyReasoning = true
		}
		// Unknown deployments use a conservative input window; known capacities
		// come from inventory. Budget against every eligible failover deployment.
		if w <= 0 {
			w = 32000
		}
		if o > 0 {
			if maxKnownOutput == 0 || o < maxKnownOutput {
				maxKnownOutput = o
			}
		} else if anyReasoning {
			o = 16384
		} else {
			o = 8192
		}
		if window == 0 || w < window {
			window = w
		}
		if output == 0 || o < output {
			output = o
		}
	}
	reserve := min(max(1024, window/20), max(1, window/4))
	outputReserve := min(output, min(8192, max(1, window/8)))
	usable := window - outputReserve - reserve
	if usable < 128 {
		return contextBudget{}, errors.New("model context window is too small for agent requests")
	}
	outputCap := 16384
	if anyReasoning {
		outputCap = 32768
	}
	windowOutputCap := max(1, min(window/2, window-reserve-128))
	if window < 16000 {
		windowOutputCap = max(1, window/8)
	}
	output = min(output, min(outputCap, windowOutputCap))
	maxOutput := min(32768, windowOutputCap)
	if maxKnownOutput > 0 {
		maxOutput = min(maxKnownOutput, max(output, windowOutputCap))
	}
	maxOutput = max(output, maxOutput)
	return contextBudget{
		Window:      window,
		Output:      output,
		MaxOutput:   maxOutput,
		OutputKnown: maxKnownOutput > 0,
		Reasoning:   anyReasoning,
		Reserve:     reserve,
		Trigger:     usable * 85 / 100,
		Target:      usable * 35 / 100,
	}, nil
}

func looksLikeReasoningModel(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	if m == "" {
		return false
	}
	for _, token := range []string{
		"gpt-5", "codex", "o1", "o3", "o4",
		"reasoner", "deepseek-r1", "-r1", "/r1", "thinking", "qwq",
		"gemini-2.5", "gemini-3",
		"claude-3-7", "claude-sonnet-4", "claude-opus-4", "claude-4",
		"glm-4.5", "glm-4.6", "glm-4.7", "glm-5", "kimi-k2",
	} {
		if strings.Contains(m, token) {
			return true
		}
	}
	return false
}

func (b contextBudget) initialOutputTokens(reasoningRequested bool) int {
	out := b.Output
	if reasoningRequested && out < 16384 {
		target := 16384
		if b.OutputKnown && b.MaxOutput > 0 {
			target = min(target, b.MaxOutput)
		} else if b.MaxOutput > 0 {
			target = min(target, b.MaxOutput)
		}
		out = max(out, target)
	}
	return out
}

func (b contextBudget) expandedOutputTokens(current int) int {
	limit := b.MaxOutput
	if !b.OutputKnown && limit < 32768 {
		windowCap := max(current, b.Window-b.Reserve-128)
		limit = min(32768, max(limit, windowCap))
	}
	if limit <= current {
		return current
	}
	return min(limit, max(current*2, 16384))
}

// A local estimate is only a fallback. CJK and other non-ASCII text need more
// tokens than English; provider usage calibrates growth during the live run.
func estimateTextTokens(text string) int {
	ascii, other := 0, 0
	for _, r := range text {
		if r < 128 {
			ascii++
		} else if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hangul, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) {
			other++
		} else {
			other += 2
		}
	}
	return (ascii+2)/3 + other
}

func estimatePayloadTokens(payload map[string]any) int {
	total := 0
	var visit func(any)
	visit = func(value any) {
		switch v := value.(type) {
		case string:
			total += estimateTextTokens(v)
		case []any:
			for _, x := range v {
				visit(x)
			}
		case []map[string]any:
			for _, x := range v {
				visit(x)
			}
		case []string:
			for _, x := range v {
				visit(x)
			}
		case json.RawMessage:
			var decoded any
			if json.Unmarshal(v, &decoded) == nil {
				visit(decoded)
			}
		case map[string]any:
			if v["type"] == "image_url" || v["type"] == "input_image" || v["type"] == "image" {
				total += 4096
				return
			}
			for key, x := range v {
				total += estimateTextTokens(key) + 1
				visit(x)
			}
		}
	}
	visit(payload["messages"])
	visit(payload["tools"])
	return total + 16
}

func estimateMessageTokens(m chatMessage) int {
	raw, _ := json.Marshal(m.ToolCalls)
	return 8 + estimateTextTokens(m.Content) + estimateTextTokens(string(raw)) + 4096*len(m.Images)
}
