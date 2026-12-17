// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import "fmt"

type gatewayParameterError string

func (p gatewayParameterError) Error() string {
	return fmt.Sprintf("this route cannot fulfill parameter %s", string(p))
}

// Convert the two OpenAI allowlist shapes into a restricted tool catalog before bridging.
func restrictGatewayTools(operation string, body map[string]any) (map[string]bool, error) {
	choice := gwMap(body["tool_choice"])
	if gwStr(choice["type"]) != "allowed_tools" {
		return nil, nil
	}
	if operation == "chat" {
		if gwInt(body["n"]) > 1 {
			return nil, gatewayParameterError("n with allowed_tools")
		}
		choice = gwMap(choice["allowed_tools"])
	}
	mode := gwStr(choice["mode"])
	if mode != "required" && mode != "auto" {
		return nil, gatewayParameterError("tool_choice.allowed_tools.mode")
	}
	name := func(tool any) string {
		t := gwMap(tool)
		if gwStr(t["type"]) != "function" {
			return ""
		}
		if operation == "chat" {
			return gwStr(gwMap(t["function"])["name"])
		}
		return gwStr(t["name"])
	}
	allowed := map[string]bool{}
	for _, tool := range gwSlice(choice["tools"]) {
		n := name(tool)
		if n == "" {
			return nil, gatewayParameterError("tool_choice.allowed_tools.tools")
		}
		allowed[n] = true
	}
	filtered := []any{}
	found := map[string]bool{}
	for _, tool := range gwSlice(body["tools"]) {
		n := name(tool)
		if allowed[n] {
			filtered = append(filtered, tool)
			found[n] = true
		}
	}
	if len(found) == 0 || len(found) != len(allowed) {
		return nil, gatewayParameterError("tool_choice.allowed_tools.tools")
	}
	body["tools"] = filtered
	body["tool_choice"] = mode
	return allowed, nil
}

func validateBridgeParameters(protocol, operation string, body map[string]any) error {
	if gwPassthrough(protocol, operation) {
		return nil
	}
	anthropic := isAnthropicProtocol(protocol)
	if operation == "responses" {
		for _, item := range gwSlice(body["include"]) {
			include := gwStr(item)
			// Stateless Responses clients (such as Codex CLI) routinely request
			// reasoning.encrypted_content when store=false. Bridged Chat/Anthropic
			// routes have no opaque encrypted reasoning token to return, so treat it
			// as a benign capability hint instead of failing the request.
			if include == "reasoning.encrypted_content" {
				continue
			}
			if include != "message.output_text.logprobs" || anthropic {
				return gatewayParameterError("include." + include)
			}
		}
		if summary := gwMap(body["reasoning"])["summary"]; summary != nil {
			s := gwStr(summary)
			// "none" disables summaries; "auto"/"concise"/"detailed" are satisfied
			// best-effort by bridged reasoning_content / Anthropic summarized thinking.
			if s != "none" && s != "auto" && s != "concise" && s != "detailed" {
				return gatewayParameterError("reasoning.summary")
			}
		}
	}
	if anthropic {
		for _, key := range []string{"top_logprobs", "prompt_cache_key", "prompt_cache_retention"} {
			if body[key] != nil {
				return gatewayParameterError(key)
			}
		}
		if body["logprobs"] == true {
			return gatewayParameterError("logprobs")
		}
	}
	if operation == "messages" {
		if gwMap(body["thinking"])["budget_tokens"] != nil {
			return gatewayParameterError("thinking.budget_tokens")
		}
		if body["cache_control"] != nil {
			return gatewayParameterError("cache_control")
		}
		for _, k := range []string{"system", "tools", "messages"} {
			for _, v := range gwSlice(body[k]) {
				b := gwMap(v)
				if b["cache_control"] != nil {
					return gatewayParameterError("cache_control")
				}
				for _, part := range gwSlice(b["content"]) {
					if gwMap(part)["cache_control"] != nil {
						return gatewayParameterError("cache_control")
					}
				}
			}
		}
	}
	return nil
}
