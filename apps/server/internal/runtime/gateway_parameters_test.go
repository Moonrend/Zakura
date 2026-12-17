// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGatewayResponseBranchIsolation(t *testing.T) {
	h, p := gatewayTestHandler(t)
	ctx := context.Background()
	header := http.Header{"X-Session-Id": []string{"branch"}}
	save := func(id, parent, input, answer string) {
		t.Helper()
		body := map[string]any{"input": input}
		if parent != "" {
			body["previous_response_id"] = parent
		}
		capture := h.captureGateway(httptest.NewRecorder(), p, header, "responses", body)
		if capture == nil {
			t.Fatal("capture unavailable")
		}
		response := map[string]any{"id": id, "object": "response", "output": []any{map[string]any{"role": "assistant", "content": answer}}}
		err := h.saveGatewayResponse(ctx, capture, body, response)
		_, _ = capture.Write(rawJSON(response))
		capture.finish(err)
		waitGatewayCapture(t, capture)
		if err != nil {
			t.Fatal(err)
		}
	}
	save("resp_root", "", "question", "answer")
	save("resp_left", "resp_root", "left", "first branch")
	save("resp_right", "resp_root", "right", "second branch")
	body := map[string]any{"previous_response_id": "resp_left", "instructions": "new instructions", "input": "continue"}
	expanded, err := h.resumeGatewayResponse(ctx, p, body)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(rawJSON(expanded["input"])); strings.Contains(got, "second branch") || !strings.Contains(got, "first branch") || !strings.Contains(got, "question") || len(gwSlice(expanded["input"])) != 5 {
		t.Fatalf("wrong continuation %s", got)
	}
	for _, field := range []string{"key", "space", "tenant"} {
		other := p
		switch field {
		case "key":
			other.APIKeyID = "other"
		case "space":
			other.SpaceID = "other"
		case "tenant":
			other.TenantID = "other"
		}
		if _, err := h.resumeGatewayResponse(ctx, other, body); !errors.Is(err, ErrNotFound) {
			t.Fatalf("accessible with different %s: %v", field, err)
		}
	}
}

func TestGatewayResponsesFilteredOutput(t *testing.T) {
	for _, stream := range []bool{true, false} {
		part := map[string]any{"content": "part", "refusal": "filtered"}
		choice := map[string]any{"finish_reason": "content_filter", "logprobs": map[string]any{"content": []any{map[string]any{"token": "part", "logprob": -0.5}}}}
		body := ""
		headers := http.Header{}
		if stream {
			choice["delta"] = part
			body = "data: " + string(rawJSON(map[string]any{"choices": []any{choice}})) + "\n\ndata: [DONE]\n\n"
			headers.Set("Content-Type", "text/event-stream")
		} else {
			choice["message"] = part
			body = string(rawJSON(map[string]any{"choices": []any{choice}}))
		}
		w := httptest.NewRecorder()
		err := copyProviderResponse(w, &ProviderResponse{Status: 200, Operation: "responses", Protocol: "openai", Stream: stream, Header: headers, Body: io.NopCloser(strings.NewReader(body))})
		if err != nil {
			t.Fatal(err)
		}
		for _, value := range []string{`"reason":"content_filter"`, `"status":"incomplete"`, `"refusal":"filtered"`, `"logprob":-0.5`, `"usage":null`} {
			if !strings.Contains(w.Body.String(), value) {
				t.Fatalf("stream=%v missing %s: %s", stream, value, w.Body.String())
			}
		}
	}
}

func TestGatewayRestrictedToolCall(t *testing.T) {
	var body map[string]any
	_ = json.Unmarshal([]byte(`{"tools":[{"type":"function","name":"search"},{"type":"function","name":"write"}],"tool_choice":{"type":"allowed_tools","mode":"required","tools":[{"type":"function","name":"search"}]}}`), &body)
	allowed, err := restrictGatewayTools("responses", body)
	if err != nil || !allowed["search"] || len(gwSlice(body["tools"])) != 1 || body["tool_choice"] != "required" {
		t.Fatal(body, err)
	}
	for _, stream := range []bool{false, true} {
		response := `{"choices":[{"message":{"tool_calls":[{"id":"x","function":{"name":"write","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`
		header := http.Header{}
		if stream {
			response = "data: " + strings.Replace(response, `"message"`, `"delta"`, 1) + "\n\ndata: [DONE]\n\n"
			header.Set("Content-Type", "text/event-stream")
		}
		w := httptest.NewRecorder()
		err = copyProviderResponse(w, &ProviderResponse{Protocol: "openai", Operation: "responses", AllowedTools: allowed, Stream: stream, Status: 200, Header: header, Body: io.NopCloser(strings.NewReader(response))})
		if err == nil || strings.Contains(w.Body.String(), `"name":"write"`) {
			t.Fatalf("unauthorized tool: %s, %v", w.Body.String(), err)
		}
	}
}

func TestGatewayStreamingUsageVisibility(t *testing.T) {
	for _, include := range []bool{true, false} {
		body := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":7}}}\n\nevent: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":2}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
		w := httptest.NewRecorder()
		var upstream gwUsage
		err := copyProviderResponse(w, &ProviderResponse{Status: 200, Protocol: "anthropic", Operation: "chat", Stream: true, IncludeUsage: include, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body)), reportUsage: func(value gwUsage) { upstream = value }})
		if err != nil || upstream.Input != 7 || upstream.Output != 2 || strings.Contains(w.Body.String(), `"prompt_tokens":7`) != include {
			t.Fatalf("include=%v usage=%+v err=%v output=%s", include, upstream, err, w.Body.String())
		}
	}
}

func TestGatewayResponsesBridgeAcceptsCodexReasoningHints(t *testing.T) {
	body := map[string]any{
		"model":   "opencode-go/deepseek-v4.1-flash",
		"input":   "hello",
		"store":   false,
		"include": []any{"reasoning.encrypted_content"},
		"reasoning": map[string]any{
			"effort":  "medium",
			"summary": "auto",
		},
	}
	for _, protocol := range []string{"openai", "anthropic"} {
		if err := validateBridgeParameters(protocol, "responses", body); err != nil {
			t.Fatalf("protocol=%s rejected benign Codex Responses hints: %v", protocol, err)
		}
	}
	badInclude := map[string]any{"include": []any{"file_search_call.results"}}
	if err := validateBridgeParameters("openai", "responses", badInclude); err == nil {
		t.Fatal("unsupported include value was not rejected")
	}
}
