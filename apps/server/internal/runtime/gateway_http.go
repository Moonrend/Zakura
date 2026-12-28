// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

func (g *Gateway) resolveCandidates(ctx context.Context, tenant, capability, model string) ([]ModelCandidate, error) {
	if model == "" {
		return g.store.ResolveCandidates(ctx, tenant, capability, model)
	}
	routes, err := g.store.ListRoutes(ctx, tenant, capability)
	if err != nil {
		return nil, err
	}
	for _, route := range routes {
		if route.ID != model {
			continue
		}
		if route.Status != "ready" {
			return nil, ErrNotFound
		}
		upstream, err := g.store.GetUpstream(ctx, tenant, route.UpstreamID)
		if err != nil || upstream.Status != "ready" {
			return nil, ErrNotFound
		}
		return []ModelCandidate{{Route: route, Upstream: upstream}}, nil
	}
	for _, name := range []string{model, catalogBaseID(model)} {
		if name == "" {
			continue
		}
		for _, route := range routes {
			if route.Status == "ready" && (route.Model == name || route.Slug == name || (route.Alias != nil && *route.Alias == name)) {
				return g.store.ResolveCandidates(ctx, tenant, capability, name)
			}
		}
		if !strings.Contains(model, "/") {
			break
		}
	}
	return nil, ErrNotFound
}

func copyProviderResponse(w http.ResponseWriter, resp *ProviderResponse) error {
	defer resp.Body.Close()
	for _, key := range []string{"Retry-After", "X-Request-Id", "Request-Id", "Openai-Processing-Ms"} {
		if value := resp.Header.Get(key); value != "" {
			w.Header().Set(key, value)
		}
	}
	if resp.Status < 200 || resp.Status >= 300 {
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxProviderErrorResponse))
		if err != nil {
			writeGatewayError(w, resp.Operation, http.StatusBadGateway, err.Error(), "upstream_error")
			return err
		}
		message := gwTruncate(gwOr(gwErrorMessage(body), http.StatusText(resp.Status)), 1000)
		if stream, ok := w.(*gatewayStreamWriter); ok {
			return stream.writeError(resp.Operation, resp.Status, message, "upstream_error")
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.Status)
		_, err = w.Write(gwErrorBody(resp.Operation, resp.Status, message, "upstream_error"))
		return err
	}
	if resp.Stream && isEventStream(resp.Header.Get("Content-Type")) {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(resp.Status)
		if gwPassthrough(resp.Protocol, resp.Operation) && resp.AllowedTools == nil {
			return copyProviderStream(w, resp.Body)
		}
		return translateGatewayStream(w, resp)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxProviderResponse+1))
	if err == nil && len(body) > maxProviderResponse {
		err = errors.New("provider response exceeds size limit")
	}
	if err != nil {
		writeGatewayError(w, resp.Operation, http.StatusBadGateway, err.Error(), "upstream_error")
		return err
	}
	if resp.AllowedTools != nil {
		res, ok := gwParseResult(resp.Protocol, body)
		if !ok {
			err = errors.New("invalid completion")
		} else {
			for _, tool := range res.ToolCalls {
				if !resp.AllowedTools[tool.Name] {
					err = errors.New("upstream returned a tool outside allowed_tools")
					break
				}
			}
		}
		if err != nil {
			writeGatewayError(w, resp.Operation, 502, err.Error(), "upstream_error")
			return err
		}
	}
	if resp.Stream && gwChatOperation(resp.Operation) {
		res, ok := gwParseResult(resp.Protocol, body)
		if !ok {
			err = errors.New("upstream returned an invalid completion")
			writeGatewayError(w, resp.Operation, http.StatusBadGateway, err.Error(), "upstream_error")
			return err
		}
		if resp.reportUsage != nil {
			resp.reportUsage(res.Usage)
		}
		res.Model = gwOr(res.Model, resp.Model)
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(resp.Status)
		encoder := &gwStreamEncoder{w: w, operation: resp.Operation, includeUsage: resp.IncludeUsage, allowedTools: resp.AllowedTools, saveResponse: resp.saveResponse}
		if err = encoder.start(res); err != nil {
			return err
		}
		for _, delta := range []gwStreamDelta{{reasoning: res.Reasoning}, {text: res.Text, logprobs: res.Logprobs}, {refusal: res.Refusal}} {
			if err = encoder.delta(delta); err != nil {
				return err
			}
		}
		for index, call := range res.ToolCalls {
			if resp.AllowedTools != nil {
				break
			}
			tool := &gwStreamTool{gwToolCall: call, index: index}
			if err = encoder.delta(gwStreamDelta{tool: tool, arguments: call.Arguments}); err != nil {
				return err
			}
		}
		return encoder.finish(res)
	}
	contentType := resp.Header.Get("Content-Type")
	if contentType == "" || gwChatOperation(resp.Operation) {
		contentType = "application/json"
	}
	w.Header().Set("Content-Type", contentType)
	if !gwPassthrough(resp.Protocol, resp.Operation) {
		result, ok := gwParseResult(resp.Protocol, body)
		if !ok {
			err = errors.New("upstream returned an invalid completion")
			writeGatewayError(w, resp.Operation, http.StatusBadGateway, err.Error(), "upstream_error")
			return err
		}
		body = gwEncodeResult(resp.Operation, result)
	}
	if resp.saveResponse != nil {
		var response map[string]any
		if err = json.Unmarshal(body, &response); err == nil {
			err = resp.saveResponse(response)
		}
		if err != nil {
			writeGatewayError(w, resp.Operation, 502, err.Error(), "upstream_error")
			return err
		}
	}
	w.WriteHeader(resp.Status)
	_, err = w.Write(body)
	return err
}

func writeGatewayError(w http.ResponseWriter, operation string, status int, message, code string) {
	if stream, ok := w.(*gatewayStreamWriter); ok {
		_ = stream.writeError(operation, status, message, code)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(gwErrorBody(operation, status, message, code))
}

func writeGatewayFailure(w http.ResponseWriter, operation string, err error) {
	status, message, code := http.StatusBadGateway, err.Error(), "upstream_error"
	var parameter gatewayParameterError
	var routeErr *gatewayRouteError
	if errors.As(err, &routeErr) && routeErr.Status > 0 {
		status = routeErr.Status
		message = gwTruncate(gwOr(gwErrorMessage(routeErr.Body), err.Error()), 1000)
		if routeErr.RetryAfter != "" {
			w.Header().Set("Retry-After", routeErr.RetryAfter)
		}
	} else if errors.As(err, &parameter) {
		status, code = http.StatusBadRequest, "unsupported_parameter"
	} else if errors.Is(err, errGatewayJSONObject) {
		status, code = http.StatusBadRequest, "unsupported_response_format"
	} else if errors.Is(err, ErrNotFound) {
		status, message, code = http.StatusNotFound, "No available model route matches the request", "model_not_found"
	}
	writeGatewayError(w, operation, status, strings.TrimSpace(message), code)
}
