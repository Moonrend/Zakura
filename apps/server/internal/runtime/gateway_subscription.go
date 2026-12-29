// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

// Use the gateway's normalized Chat representation on both sides so internal
// agent rounds and public API clients see the same tool calls and usage.
func codexRequest(chat map[string]any) map[string]any {
	var instructions []string
	input := []any{}
	for _, raw := range gwSlice(chat["messages"]) {
		m := gwMap(raw)
		role := gwStr(m["role"])
		text := gwContentText(m["content"])
		switch role {
		case "system", "developer":
			instructions = append(instructions, text)
			continue
		case "tool":
			input = append(input, map[string]any{"type": "function_call_output", "call_id": m["tool_call_id"], "output": text})
			continue
		}
		var parts []any
		kind := "input_text"
		if role == "assistant" {
			kind = "output_text"
		}
		if text != "" {
			parts = append(parts, map[string]any{"type": kind, "text": text})
		}
		for _, p := range gwSlice(m["content"]) {
			part := gwMap(p)
			if part["type"] == "image_url" {
				parts = append(parts, map[string]any{"type": "input_image", "image_url": gwImageURL(part["image_url"])})
			}
		}
		if len(parts) > 0 {
			input = append(input, map[string]any{"role": role, "type": "message", "content": parts})
		}
		for _, item := range gwSlice(m["tool_calls"]) {
			call := gwMap(item)
			fn := gwMap(call["function"])
			input = append(input, map[string]any{"type": "function_call", "call_id": call["id"], "name": fn["name"], "arguments": fn["arguments"]})
		}
	}
	out := map[string]any{"model": chat["model"], "input": input, "instructions": strings.Join(instructions, "\n\n"), "store": false, "stream": true}
	var tools []any
	for _, raw := range gwSlice(chat["tools"]) {
		if fn := gwMap(gwMap(raw)["function"]); fn != nil {
			fn["type"] = "function"
			tools = append(tools, fn)
		}
	}
	if len(tools) > 0 {
		out["tools"] = tools
	}
	if choice := chat["tool_choice"]; choice != nil {
		if f := gwMap(gwMap(choice)["function"]); f != nil {
			choice = map[string]any{"type": "function", "name": f["name"]}
		}
		out["tool_choice"] = choice
	}
	if effort := gwStr(chat["reasoning_effort"]); effort != "" {
		out["reasoning"] = map[string]any{"effort": effort, "summary": "auto"}
	}
	if format := gwMap(chat["response_format"]); format != nil {
		if schema := gwMap(format["json_schema"]); schema != nil {
			format = schema
			format["type"] = "json_schema"
		}
		out["text"] = map[string]any{"format": format}
	}
	for _, k := range []string{"parallel_tool_calls", "prompt_cache_key"} {
		if chat[k] != nil {
			out[k] = chat[k]
		}
	}
	return out
}

func (g *Gateway) geminiProject(ctx context.Context, cfg upstreamConfig) (string, error) {
	target, err := g.providerURL(cfg.BaseURL, "/v1internal:loadCodeAssist")
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), strings.NewReader(`{"metadata":{"ideType":"IDE_UNSPECIFIED","platform":"PLATFORM_UNSPECIFIED","pluginType":"GEMINI"}}`))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	applyUpstreamHeaders(req, "gemini-cli", cfg)
	resp, err := clientWithTimeout(g.providerHTTPClient(), cfg.Timeout).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var v struct {
		Project string `json:"cloudaicompanionProject"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&v) != nil || v.Project == "" {
		return "", fmt.Errorf("Google Code Assist 未返回可用项目（HTTP %d），请先在 Gemini CLI 中完成账号设置", resp.StatusCode)
	}
	return v.Project, nil
}

// Some Code Assist accounts only advertise models in the CLI's quota buckets.
func (g *Gateway) geminiQuotaModels(ctx context.Context, cfg upstreamConfig) ([]remoteModel, error) {
	project, err := g.geminiProject(ctx, cfg)
	if err != nil {
		return nil, err
	}
	target, err := g.providerURL(cfg.BaseURL, "/v1internal:retrieveUserQuota")
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(rawJSON(map[string]string{"project": project})))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	applyUpstreamHeaders(req, "gemini-cli", cfg)
	resp, err := clientWithTimeout(g.providerHTTPClient(), cfg.Timeout).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var quota struct {
		Buckets []struct {
			ModelID string `json:"modelId"`
		} `json:"buckets"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&quota) != nil || quota.Buckets == nil {
		return nil, fmt.Errorf("无法读取 Gemini 账号的模型配额（HTTP %d）", resp.StatusCode)
	}
	var models []remoteModel
	seen := map[string]bool{}
	for _, bucket := range quota.Buckets {
		id := strings.TrimSpace(bucket.ModelID)
		if id != "" && !seen[id] {
			seen[id] = true
			models = append(models, remoteModel{ID: id, Capability: "chat", OwnedBy: "google"})
		}
	}
	slices.SortFunc(models, func(a, b remoteModel) int { return strings.Compare(a.ID, b.ID) })
	return models, nil
}

func geminiRequest(chat map[string]any, project string) map[string]any {
	req := map[string]any{"session_id": gwID("")}
	var contents, system, tools []any
	names := map[string]string{}
	for _, raw := range gwSlice(chat["messages"]) {
		m := gwMap(raw)
		role := gwStr(m["role"])
		text := gwContentText(m["content"])
		var parts []any
		switch role {
		case "system", "developer":
			system = append(system, map[string]string{"text": text})
			continue
		case "tool":
			role = "user"
			name := names[gwStr(m["tool_call_id"])]
			parts = append(parts, map[string]any{"functionResponse": map[string]any{"name": name, "response": map[string]any{"output": text}}})
		default:
			if role == "assistant" {
				role = "model"
			}
			if text != "" {
				parts = append(parts, map[string]string{"text": text})
			}
			for _, raw := range gwSlice(m["content"]) {
				p := gwMap(raw)
				if p["type"] == "image_url" {
					src := gwMap(gwImageBlock(gwImageURL(p["image_url"]))["source"])
					if src["type"] == "base64" {
						parts = append(parts, map[string]any{"inlineData": map[string]any{"mimeType": src["media_type"], "data": src["data"]}})
					}
				}
			}
			for _, raw := range gwSlice(m["tool_calls"]) {
				call := gwMap(raw)
				fn := gwMap(call["function"])
				names[gwStr(call["id"])] = gwStr(fn["name"])
				parts = append(parts, map[string]any{"functionCall": map[string]any{"name": fn["name"], "args": gwToolInput(fn["arguments"])}})
			}
		}
		if len(parts) > 0 {
			contents = append(contents, map[string]any{"role": role, "parts": parts})
		}
	}
	req["contents"] = contents
	if len(system) > 0 {
		req["systemInstruction"] = map[string]any{"parts": system}
	}
	for _, raw := range gwSlice(chat["tools"]) {
		if f := gwMap(gwMap(raw)["function"]); f != nil {
			tools = append(tools, map[string]any{"name": f["name"], "description": f["description"], "parametersJsonSchema": f["parameters"]})
		}
	}
	if len(tools) > 0 {
		req["tools"] = []any{map[string]any{"functionDeclarations": tools}}
	}
	gen := map[string]any{}
	for key, out := range map[string]string{"temperature": "temperature", "top_p": "topP", "max_tokens": "maxOutputTokens", "max_completion_tokens": "maxOutputTokens"} {
		if chat[key] != nil {
			gen[out] = chat[key]
		}
	}
	if format := gwMap(chat["response_format"]); format["type"] == "json_object" || format["type"] == "json_schema" {
		gen["responseMimeType"] = "application/json"
		if schema := gwMap(format["json_schema"])["schema"]; schema != nil {
			gen["responseJsonSchema"] = schema
		}
	}
	req["generationConfig"] = gen
	return map[string]any{"model": chat["model"], "project": project, "user_prompt_id": gwID(""), "request": req}
}

func geminiResult(data []byte, model string) (gwResult, error) {
	var envelope map[string]any
	_ = json.Unmarshal(data, &envelope)
	response := gwMap(envelope["response"])
	candidates := gwSlice(response["candidates"])
	if len(candidates) == 0 {
		return gwResult{}, errors.New("Google Code Assist 未返回候选回复")
	}
	c := gwMap(candidates[0])
	res := gwResult{ID: gwStr(envelope["traceId"]), Model: model, Finish: "stop"}
	for _, raw := range gwSlice(gwMap(c["content"])["parts"]) {
		p := gwMap(raw)
		if p["thought"] == true {
			res.Reasoning += gwStr(p["text"])
		} else {
			res.Text += gwStr(p["text"])
		}
		if fn := gwMap(p["functionCall"]); fn != nil {
			res.ToolCalls = append(res.ToolCalls, gwToolCall{ID: gwOr(gwStr(fn["id"]), gwID("call_")), Name: gwStr(fn["name"]), Arguments: string(rawJSON(fn["args"]))})
		}
	}
	if u := gwMap(response["usageMetadata"]); u != nil {
		res.Usage = gwUsage{Input: gwInt(u["promptTokenCount"]), Output: gwInt(u["candidatesTokenCount"]) + gwInt(u["thoughtsTokenCount"]), Reasoning: gwInt(u["thoughtsTokenCount"]), CacheRead: gwInt(u["cachedContentTokenCount"]), Seen: true}
	}
	switch c["finishReason"] {
	case "MAX_TOKENS":
		res.Finish = "length"
	case "SAFETY", "BLOCKLIST", "PROHIBITED_CONTENT":
		res.Finish = "content_filter"
	}
	return res, nil
}

func normalizeSubscriptionResponse(resp *http.Response, protocol, model string, stream bool) error {
	body := resp.Body
	if protocol == "codex" && isEventStream(resp.Header.Get("Content-Type")) && stream {
		reader, writer := io.Pipe()
		go func() {
			defer body.Close()
			_, err := readCodexStream(body, writer, model)
			_ = writer.CloseWithError(err)
		}()
		resp.Body = reader
		return nil
	}
	defer body.Close()
	var result gwResult
	var err error
	if protocol == "codex" && isEventStream(resp.Header.Get("Content-Type")) {
		result, err = readCodexStream(body, nil, model)
	} else {
		data, e := io.ReadAll(io.LimitReader(body, maxProviderResponse+1))
		if e != nil {
			return e
		}
		if len(data) > maxProviderResponse {
			return errors.New("provider response too large")
		}
		if protocol == "gemini-cli" {
			result, err = geminiResult(data, model)
		} else {
			var ok bool
			result, ok = gwParseResponsesResult(data)
			if !ok {
				return errors.New("invalid Codex response")
			}
		}
	}
	if err != nil {
		return err
	}
	resp.Header.Set("Content-Type", "application/json")
	resp.Body = io.NopCloser(bytes.NewReader(rawJSON(encodeChatCompletion(result))))
	return nil
}

func readCodexStream(body io.Reader, out io.Writer, model string) (gwResult, error) {
	reader := gwNewSSEReader(body)
	decoder := gwStreamDecoder{}
	id := gwID("chatcmpl-")
	write := func(delta map[string]any, finish any, usage any) error {
		item := map[string]any{"id": id, "model": model, "object": "chat.completion.chunk", "choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}}
		if usage != nil {
			item["usage"] = usage
		}
		_, err := fmt.Fprintf(out, "data: %s\n\n", rawJSON(item))
		return err
	}
	for {
		ev, err := reader.Next()
		if err != nil {
			return gwResult{}, errors.New("Codex response interrupted")
		}
		prior := decoder.result
		deltas, err := decoder.consumeResponses(ev)
		if err != nil {
			return gwResult{}, err
		}
		if out != nil {
			for _, d := range deltas {
				delta := map[string]any{}
				if d.text != "" {
					delta["content"] = d.text
				}
				if d.reasoning != "" {
					delta["reasoning_content"] = d.reasoning
				}
				if d.refusal != "" {
					delta["refusal"] = d.refusal
				}
				if err = write(delta, nil, nil); err != nil {
					return gwResult{}, err
				}
			}
		}
		if !decoder.complete {
			continue
		}
		res := decoder.result
		if out != nil {
			if prior.Text == "" && res.Text != "" {
				if err = write(map[string]any{"content": res.Text}, nil, nil); err != nil {
					return res, err
				}
			}
			for i, tool := range res.ToolCalls {
				call := map[string]any{"index": i, "id": tool.ID, "type": "function", "function": map[string]any{"name": tool.Name, "arguments": tool.Arguments}}
				if err = write(map[string]any{"tool_calls": []any{call}}, nil, nil); err != nil {
					return res, err
				}
			}
			if err = write(map[string]any{}, gwChatFinish(res.Finish, len(res.ToolCalls) > 0), gwOpenAIUsageMap(res.Usage)); err != nil {
				return res, err
			}
			_, err = io.WriteString(out, "data: [DONE]\n\n")
		}
		return res, err
	}
}
