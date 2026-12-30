// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
	"github.com/go-chi/chi/v5"
)

// Keep chat's original key so older clients and gateway mappings continue to
// work. Each pair is an alias and an optional fixed route in this tenant.
var spaceModelFields = map[string]string{
	"model": "chat", "compactModel": "chat", "toolModel": "chat", "titleModel": "chat", "memoryModel": "chat", "visionModel": "chat",
	"embeddingModel": "embedding", "rerankModel": "rerank", "imageModel": "image", "videoModel": "video", "evaluationModel": "evaluation",
}

func spaceModelSelector(cloud map[string]any, capability string) string {
	key := capability + "Model"
	if capability == "chat" {
		key = "model"
	}
	if _, ok := spaceModelFields[key]; !ok {
		return ""
	}
	return firstNonEmpty(gwStr(cloud[key+"RouteId"]), gwStr(cloud[key]))
}

func gatewayHasImage(input any) bool {
	switch x := input.(type) {
	case []any:
		for _, item := range x {
			if gatewayHasImage(item) {
				return true
			}
		}
	case map[string]any:
		switch x["type"] {
		case "image", "image_url", "input_image":
			return true
		}
		return gatewayHasImage(x["content"])
	}
	return false
}

func (h *handler) spaceGatewayConfig(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	id := chi.URLParam(r, "id")
	if p.IsResourceBound() && (p.AgentID != "" || p.SpaceID != "" && p.SpaceID != id) {
		httpx.Error(w, http.StatusForbidden, "Space access denied")
		return
	}
	if err := httpx.AuthorizeResource(r.Context(), h.deps, p, id, ""); err != nil {
		statusErr(w, err)
		return
	}
	space, err := h.store.GetSpace(r.Context(), p.TenantID, id)
	if err != nil {
		statusErr(w, err)
		return
	}
	var config map[string]any
	_ = json.Unmarshal(space.Config, &config)
	if r.Method == http.MethodPut {
		var patch map[string]any
		if httpx.DecodeJSON(r, &patch) != nil || patch == nil {
			httpx.Error(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		for key, value := range patch {
			if strings.TrimSuffix(key, "RouteId") == "evaluationModel" && !interactiveCan(p, perm.ApprovalsManage) {
				httpx.PermissionDenied(w, perm.ApprovalsManage)
				return
			}
			if _, ok := spaceModelFields[strings.TrimSuffix(key, "RouteId")]; ok {
				if value != nil {
					text, valid := value.(string)
					if !valid {
						httpx.Error(w, 400, "model selection must be a string")
						return
					}
					patch[key] = strings.TrimSpace(text)
				}
				continue
			}
			switch key {
			case "gatewayRequestDefaults":
				if err := validateGatewayDefaults(value); err != nil {
					httpx.Error(w, 400, err.Error())
					return
				}
			case "gatewayModelMap":
				if value != nil {
					mapping, ok := value.(map[string]any)
					if !ok {
						httpx.Error(w, http.StatusBadRequest, "gatewayModelMap must be an object")
						return
					}
					for _, target := range mapping {
						if _, ok := target.(string); !ok {
							httpx.Error(w, http.StatusBadRequest, "model map values must be strings")
							return
						}
					}
				}
			default:
				httpx.Error(w, http.StatusBadRequest, "unsupported gateway setting")
				return
			}
		}
		for field, capability := range spaceModelFields {
			alias, changed := patch[field]
			fixed, pinned := patch[field+"RouteId"]
			if changed && !pinned {
				patch[field+"RouteId"] = nil
			}
			if gwStr(fixed) == "" {
				continue
			}
			route, e := h.loadModelRouteForTenant(r.Context(), p.TenantID, gwStr(fixed))
			if e != nil || route.Status != "ready" || route.Capability != capability || (gwStr(alias) != "" && route.Model != alias && (route.Alias == nil || *route.Alias != alias)) {
				httpx.Error(w, 400, "model route is unavailable for this purpose")
				return
			}
			if upstream, err := h.store.GetUpstream(r.Context(), p.TenantID, route.UpstreamID); err != nil || upstream.Status != "ready" {
				httpx.Error(w, 400, "model upstream is unavailable")
				return
			}
			patch[field] = route.Model
			if route.Alias != nil && *route.Alias != "" {
				patch[field] = *route.Alias
			}
		}
		config, err = h.store.mutateSpaceConfig(r.Context(), p.TenantID, id, func(current map[string]any) error {
			cloud := gwMap(current["cloud"])
			if cloud == nil {
				cloud = map[string]any{}
			}
			for key, value := range patch {
				if value == nil || value == "" {
					delete(cloud, key)
				} else {
					cloud[key] = value
				}
			}
			current["cloud"] = cloud
			return nil
		})
		if err != nil {
			statusErr(w, err)
			return
		}
	}
	cloud := gwMap(config["cloud"])
	gateway := map[string]any{}
	for key, value := range cloud {
		if _, ok := spaceModelFields[strings.TrimSuffix(key, "RouteId")]; ok {
			gateway[key] = value
		}
	}
	for _, key := range []string{"gatewayModelMap", "gatewayRequestDefaults"} {
		if value, ok := cloud[key]; ok {
			gateway[key] = value
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"cloud": gateway})
}

var gatewayDefaultFields = map[string]string{
	"chat":      " response_format temperature top_p max_tokens max_completion_tokens stop frequency_penalty presence_penalty seed reasoning_effort parallel_tool_calls ",
	"responses": " text temperature top_p max_output_tokens reasoning parallel_tool_calls ",
	"messages":  " output_config temperature top_p top_k max_tokens stop_sequences ",
}

func validateGatewayDefaults(value any) error {
	if value == nil {
		return nil
	}
	defaults := gwMap(value)
	if defaults == nil {
		return fmt.Errorf("gatewayRequestDefaults must be an object")
	}
	for operation, raw := range defaults {
		allowed, ok := gatewayDefaultFields[operation]
		fields := gwMap(raw)
		if !ok || fields == nil {
			return fmt.Errorf("expected chat, responses or messages with an options object")
		}
		for key, val := range fields {
			if key == "" || strings.ContainsAny(key, " \t\r\n") || !strings.Contains(allowed, " "+key+" ") || val == nil {
				return fmt.Errorf("unsupported %s default: %s", operation, key)
			}
			valid := true
			switch key {
			case "temperature", "top_p", "frequency_penalty", "presence_penalty", "max_tokens", "max_completion_tokens", "max_output_tokens", "top_k", "seed":
				n, ok := gwNum(val)
				valid = ok
				switch key {
				case "temperature":
					valid = ok && n >= 0 && n <= 2 && (operation != "messages" || n <= 1)
				case "top_p":
					valid = ok && n >= 0 && n <= 1
				case "frequency_penalty", "presence_penalty":
					valid = ok && n >= -2 && n <= 2
				case "seed":
					valid = ok && math.Trunc(n) == n
				default:
					valid = ok && math.Trunc(n) == n && n > 0
				}
			case "parallel_tool_calls":
				_, valid = val.(bool)
			case "reasoning_effort":
				valid = gwStr(val) != ""
			case "response_format":
				valid = validGatewayFormat(val, "chat")
			case "reasoning", "output_config", "text":
				obj := gwMap(val)
				valid = obj != nil
				if f, ok := obj["format"]; ok {
					valid = key != "reasoning" && validGatewayFormat(f, operation)
				}
			case "stop", "stop_sequences":
				if key == "stop" && gwStr(val) != "" {
					break
				}
				seqs := gwSlice(val)
				valid = len(seqs) > 0
				for _, seq := range seqs {
					if gwStr(seq) == "" {
						valid = false
					}
				}
			}
			if !valid {
				return fmt.Errorf("invalid %s default: %s", operation, key)
			}
		}
		if fields["max_tokens"] != nil && fields["max_completion_tokens"] != nil {
			return fmt.Errorf("choose one token limit for %s", operation)
		}
		if operation == "messages" && fields["temperature"] != nil && fields["top_p"] != nil {
			return fmt.Errorf("choose temperature or top_p for messages")
		}
	}
	return nil
}

func validGatewayFormat(value any, operation string) bool {
	f := gwMap(value)
	switch gwStr(f["type"]) {
	case "text", "json_object":
		return operation != "messages"
	case "json_schema":
		if operation == "chat" {
			f = gwMap(f["json_schema"])
		}
		return gwMap(f["schema"]) != nil && (operation == "messages" || gwStr(f["name"]) != "")
	}
	return false
}

func applyGatewayDefaults(operation string, body, defaults map[string]any) {
	_, explicitP := body["top_p"]
	_, explicitTemp := body["temperature"]
	for key, value := range gwMap(defaults[operation]) {
		if key == "max_tokens" && body["max_completion_tokens"] != nil || key == "max_completion_tokens" && body["max_tokens"] != nil {
			continue
		}
		if key == "temperature" && explicitP || key == "top_p" && explicitTemp {
			continue
		}
		if key == "output_config" && body["output_format"] != nil {
			obj := map[string]any{}
			for field, def := range gwMap(value) {
				if field != "format" {
					obj[field] = def
				}
			}
			if len(obj) == 0 {
				continue
			}
			value = obj
		}
		current, exists := body[key]
		if !exists {
			body[key] = value
			continue
		}
		if key != "text" && key != "output_config" && key != "reasoning" {
			continue
		}
		obj := gwMap(current)
		if obj != nil {
			for field, def := range gwMap(value) {
				if _, set := obj[field]; !set {
					obj[field] = def
				}
			}
		}
	}
}
