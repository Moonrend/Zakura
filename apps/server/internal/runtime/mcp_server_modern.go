// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

// mcpServerCapabilities is what Zakura's MCP endpoint offers in both eras.
func mcpServerCapabilities() map[string]any {
	return map[string]any{"tools": map[string]any{"listChanged": true}, "resources": map[string]any{"subscribe": false, "listChanged": false}, "prompts": map[string]any{"listChanged": false}, "completions": map[string]any{}}
}

func mcpCacheableMethod(method string) bool {
	switch method {
	case "server/discover", "tools/list", "prompts/list", "resources/list", "resources/templates/list", "resources/read":
		return true
	}
	return false
}

// mcpModernRequestError checks a 2026-07-28 request against its HTTP headers.
// It returns the HTTP status and JSON-RPC error to send, or nil when valid.
func mcpModernRequestError(r *http.Request, method string, params map[string]any) (int, map[string]any) {
	meta, _ := params["_meta"].(map[string]any)
	version, _ := meta[mcpMetaProtocolVersion].(string)
	header := strings.TrimSpace(r.Header.Get("MCP-Protocol-Version"))
	mismatch := func(format string, args ...any) (int, map[string]any) {
		return http.StatusBadRequest, map[string]any{"code": mcpErrHeaderMismatch, "message": "Header mismatch: " + fmt.Sprintf(format, args...)}
	}
	if version == "" {
		return mismatch("request lacks _meta %q", mcpMetaProtocolVersion)
	}
	if !mcpIsModernVersion(version) {
		return http.StatusBadRequest, mcpUnsupportedVersionError(version)
	}
	if header != version {
		return mismatch("MCP-Protocol-Version header %q does not match body value %q", header, version)
	}
	if level, ok := meta[mcpMetaLogLevel]; ok {
		// Zakura never emits notifications/message, but an unknown level is
		// still invalid params.
		if s, _ := level.(string); mcpLogLevels[s] == 0 && s != "debug" {
			return http.StatusOK, map[string]any{"code": -32602, "message": "Invalid params: unknown log level"}
		}
	}
	if got := r.Header.Get("Mcp-Method"); got != method {
		return mismatch("Mcp-Method header %q does not match body value %q", got, method)
	}
	if name, ok := mcpRequestName(method, params); ok {
		raw := r.Header.Get("Mcp-Name")
		decoded, err := mcpDecodeHeaderValue(raw)
		if raw == "" || err != nil || decoded != name {
			return mismatch("Mcp-Name header does not match body value")
		}
	}
	return 0, nil
}

// mcpModernResult adds the fields every 2026-07-28 result carries.
func mcpModernResult(method string, result any) map[string]any {
	var out map[string]any
	switch v := result.(type) {
	case map[string]any:
		out = mcpCloneMap(v)
	default:
		raw, _ := json.Marshal(result)
		if json.Unmarshal(raw, &out) != nil || out == nil {
			out = map[string]any{}
		}
	}
	if _, ok := out["resultType"]; !ok {
		out["resultType"] = "complete"
	}
	mcpSetMeta(out, map[string]any{mcpMetaServerInfo: mcpImplementationInfo()})
	// Interim input_required results are not cacheable.
	if mcpCacheableMethod(method) && out["resultType"] == "complete" {
		// Lists depend on the caller's grants and policies, which change
		// without a notification reaching every cache.
		if _, ok := out["ttlMs"]; !ok {
			out["ttlMs"] = 0
		}
		out["cacheScope"] = "private"
	}
	return out
}

func mcpDiscoverResult() map[string]any {
	return map[string]any{"supportedVersions": mcpSupportedProtocolVersions(), "capabilities": mcpServerCapabilities()}
}

func (h *handler) mcpCatalogRevision(r *http.Request, p httpx.Principal, space string) (string, error) {
	exposed, err := h.exposedMCPTools(r, p, "", space)
	if err != nil {
		return "", err
	}
	builtins, err := h.mcpBuiltinTools(r.Context(), p, space)
	if err != nil {
		return "", err
	}
	return catalogRevision(append(builtins, mcpDiscoveryCatalog(exposed).Tools...)), nil
}

// listenMCPSubscriptions serves subscriptions/listen: an SSE response that
// acknowledges the honored filter, then carries tools list changes tagged
// with the subscription ID until the stream ends.
func (h *handler) listenMCPSubscriptions(w http.ResponseWriter, r *http.Request, p httpx.Principal, space string, id any, params map[string]any, interval time.Duration) {
	filter, _ := params["notifications"].(map[string]any)
	tools, _ := filter["toolsListChanged"].(bool)
	honored := map[string]any{}
	if tools {
		honored["toolsListChanged"] = true
	}
	until := time.Now().Add(2 * time.Minute)
	if !p.OAuthExpiresAt.IsZero() && p.OAuthExpiresAt.Before(until) {
		until = p.OAuthExpiresAt
	}
	ctx, cancel := context.WithDeadline(r.Context(), until)
	defer cancel()
	r = r.WithContext(ctx)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	controller := http.NewResponseController(w)
	meta := map[string]any{mcpMetaSubscriptionID: id}
	send := func(frame any) bool {
		data, err := json.Marshal(frame)
		if err != nil {
			return false
		}
		if _, err = fmt.Fprintf(w, "event: message\ndata: %s\n\n", data); err != nil {
			return false
		}
		return controller.Flush() == nil
	}
	if !send(map[string]any{"jsonrpc": "2.0", "method": "notifications/subscriptions/acknowledged", "params": map[string]any{"_meta": meta, "notifications": honored}}) {
		return
	}
	watcher := newMCPToolsWatcher(interval)
	defer watcher.close()
	cover := func() {
		if instances, err := h.accessibleMCPInstances(r, mcpScopedPrincipal(p, space, p.AgentID), space); err == nil {
			watcher.cover(h, instances)
		}
	}
	previous := ""
	if tools {
		cover()
		previous, _ = h.mcpCatalogRevision(r, p, space)
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-watcher.wake:
		case <-r.Context().Done():
			if ctx.Err() == context.DeadlineExceeded {
				// Graceful closure: answer the listen request, then close.
				send(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"resultType": "complete", "_meta": meta}})
			}
			return
		case <-ticker.C:
		}
		if !tools {
			if _, err := fmt.Fprint(w, ":\n\n"); err != nil || controller.Flush() != nil {
				return
			}
			continue
		}
		cover()
		revision, err := h.mcpCatalogRevision(r, p, space)
		if err != nil {
			if ctx.Err() == nil {
				return
			}
			continue
		}
		if revision != previous {
			previous = revision
			if !send(map[string]any{"jsonrpc": "2.0", "method": "notifications/tools/list_changed", "params": map[string]any{"_meta": meta}}) {
				return
			}
		} else if _, err := fmt.Fprint(w, ":\n\n"); err != nil || controller.Flush() != nil {
			return
		}
	}
}

func mcpBearerChallenge(publicURL, path string) string {
	return fmt.Sprintf(`Bearer resource_metadata="%s/.well-known/oauth-protected-resource%s", scope="mcp"`, strings.TrimRight(publicURL, "/"), path)
}

// mcpChallengeWriter adds the Bearer challenge to every 401 from the MCP
// endpoint, including rejected (not only missing) tokens.
type mcpChallengeWriter struct {
	http.ResponseWriter
	challenge string
}

func (w *mcpChallengeWriter) WriteHeader(status int) {
	if status == http.StatusUnauthorized && w.Header().Get("WWW-Authenticate") == "" {
		w.Header().Set("WWW-Authenticate", w.challenge)
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *mcpChallengeWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *mcpChallengeWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
