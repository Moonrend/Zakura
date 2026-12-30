// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// mcpRPC sends one MCP request to an upstream instance and returns its final
// result: credentials are refreshed once on 401 (or known expiry), then
// input_required rounds are answered and task handles awaited. Results that
// carry no resultType (every pre-2026-07-28 server) are complete as-is, so
// the plain call path costs one substring check.
func (h *handler) mcpRPC(ctx context.Context, inst mcpInstance, method string, params any) (json.RawMessage, error) {
	params, err := mcpApplyPassthroughRetry(ctx, inst, method, params)
	if err != nil {
		return nil, err
	}
	result, err := h.mcpRPCAuthed(ctx, inst, method, params)
	if err != nil {
		return nil, err
	}
	return h.mcpResolveResult(ctx, inst, method, params, result)
}

// mcpRPCAuthed is one request with at most one token refresh and retry.
func (h *handler) mcpRPCAuthed(ctx context.Context, inst mcpInstance, method string, params any) (json.RawMessage, error) {
	started := time.Now()
	result, err := h.mcpRPCOnce(ctx, inst, method, params)
	if err == nil {
		return result, nil
	}
	expired := errors.Is(err, errMCPTokenExpired)
	var status *mcpHTTPStatusError
	if !expired && !(errors.As(err, &status) && status.Status == http.StatusUnauthorized) {
		return nil, err
	}
	refreshed, managed, refreshErr := h.refreshMCPUpstreamToken(ctx, inst, started)
	if !managed {
		if expired {
			return nil, mcpCoded(mcpCodeAuthRequired, "the MCP access token expired")
		}
		return nil, err
	}
	if refreshErr != nil {
		return nil, refreshErr
	}
	result, err = h.mcpRPCOnce(ctx, refreshed, method, params)
	if err != nil {
		if errors.As(err, &status) && status.Status == http.StatusUnauthorized || errors.Is(err, errMCPTokenExpired) {
			return nil, h.mcpAuthRequired(ctx, refreshed, "the MCP server rejected the refreshed credential; reconnect the server")
		}
		return nil, err
	}
	return result, nil
}
