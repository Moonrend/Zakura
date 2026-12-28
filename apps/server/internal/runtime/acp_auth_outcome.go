// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

// acpAuthCodeFailed marks a protocol authentication the adapter definitively
// rejected. The profile lock is released and the user may retry immediately.
const acpAuthCodeFailed = "auth_failed"

// acpAuthStepError names the protocol step that failed inside an
// authenticate/logout exchange (authenticate, session/new or logout).
type acpAuthStepError struct {
	Step string
	Err  error
}

func (e *acpAuthStepError) Error() string { return e.Step + ": " + e.Err.Error() }
func (e *acpAuthStepError) Unwrap() error { return e.Err }

// A transport may surface a disconnect or cancellation as a JSON-RPC
// internal error. Do not treat it as an answer, even if the select in call
// picked the reply channel before noticing the connection had closed.
func (rt *acpLiveRuntime) replyError(ctx context.Context, err error) error {
	var rpcErr *acpRPCError
	if !errors.As(err, &rpcErr) {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var disconnected <-chan struct{}
	if rt.runner != nil {
		disconnected = rt.runner.done
	}
	select {
	case <-disconnected:
		return errors.New("ACP runner disconnected before confirming the request")
	case <-rt.done:
		return errors.New("ACP adapter closed before confirming the request")
	default:
		return err
	}
}

func (rt *acpLiveRuntime) authOutcomeDefinite(ctx context.Context, err error) bool {
	var rpcErr *acpRPCError
	return errors.As(rt.replyError(ctx, err), &rpcErr)
}

func acpAuthStep(err error) string {
	var step *acpAuthStepError
	if errors.As(err, &step) {
		return step.Step
	}
	return ""
}

// Only a structured adapter answer can supply user-visible detail. Admission,
// transport and snapshot errors may contain internal runner or database data.
func writeACPAuthFailed(w http.ResponseWriter, operation string, err error) {
	message := "ACP " + operation + " could not finish. Reconnect to check the account and retry."
	switch acpAuthStep(err) {
	case "authenticate", "logout":
		message = "ACP " + operation + " failed; retry or choose another sign-in method."
	case "session/new":
		message = "ACP sign-in answered, but the session could not reopen. Reconnect to check the account."
	}
	var rpc *acpRPCError
	if errors.As(err, &rpc) {
		message += " " + rpc.Error()
	}
	httpx.JSON(w, http.StatusConflict, map[string]any{
		"error":     message,
		"code":      acpAuthCodeFailed,
		"retryable": true,
	})
}

// logACPAuthFailure records what hk1 previously dropped: profile, method,
// node, protocol step, JSON-RPC error and a redacted stderr tail.
func logACPAuthFailure(live *acpLiveRuntime, operation, method, nodeID string, err error, definite bool) {
	attrs := []any{
		"operation", operation,
		"tenant", live.tenantID,
		"space", live.spaceID,
		"agent", live.agentID,
		"session", live.sid,
		"profile", live.profileID,
		"method", acpErrorText(method),
		"node", nodeID,
		"image", live.adapterImage,
		"step", acpAuthStep(err),
		"definite", definite,
		"error", acpErrorText(err.Error()),
	}
	var rpcErr *acpRPCError
	if errors.As(err, &rpcErr) {
		attrs = append(attrs, "rpcCode", rpcErr.Code)
	}
	if tail := live.stderr.summary(); tail != "" {
		attrs = append(attrs, "stderr", tail)
	}
	slog.Warn("ACP authentication failed", attrs...)
}

const acpRPCDetailLimit = 400

// acpRPCErrorDetail extracts a human-readable cause from JSON-RPC error data.
func acpRPCErrorDetail(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) != nil {
		var object map[string]any
		if json.Unmarshal(raw, &object) == nil {
			for _, key := range []string{"message", "details", "error", "reason"} {
				if value, ok := object[key].(string); ok && strings.TrimSpace(value) != "" {
					text = value
					break
				}
			}
			if text == "" {
				// Structured data such as {"method": "..."} adds nothing a user can act on.
				return ""
			}
		} else {
			return ""
		}
	}
	return acpErrorText(text)
}

func acpErrorText(text string) string {
	text = strings.Join(strings.Fields(acpRedactSecrets(text)), " ")
	if len(text) > acpRPCDetailLimit {
		text = strings.ToValidUTF8(text[:acpRPCDetailLimit], "") + "…"
	}
	return text
}

var acpSecretPatterns = []struct {
	re   *regexp.Regexp
	repl string
}{
	{regexp.MustCompile(`(?i)https?://[^\s"'<>?]+\?[^\s"'<>]+`), "[REDACTED URL]"},
	{regexp.MustCompile(`(?i)((?:user|device)[ _-]?code["']?\s*[:=]\s*["']?)[^"'\s,;&}]+`), "${1}[REDACTED]"},
	{regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=\-]+`), "$1 [REDACTED]"},
	{regexp.MustCompile(`(?i)((?:api[_-]?key|apikey|auth[_-]?token|access[_-]?token|refresh[_-]?token|id[_-]?token|client[_-]?secret|secret|password|passwd|authorization|token|cookie)["']?\s*[:=]\s*["']?)[^"'\s,;&}]+`), "${1}[REDACTED]"},
	{regexp.MustCompile(`\b(?:sk-|sk_|xai-|zak_|ghp_|gho_|ghu_|ghs_|github_pat_|vck_|AIza|ya29\.|eyJ)[A-Za-z0-9._\-]{6,}`), "[REDACTED]"},
	{regexp.MustCompile(`\b[A-Za-z0-9_\-]{40,}\b`), "[REDACTED]"},
}

// acpRedactSecrets removes credentials an adapter may echo in errors/stderr.
func acpRedactSecrets(text string) string {
	for _, pattern := range acpSecretPatterns {
		text = pattern.re.ReplaceAllString(text, pattern.repl)
	}
	return text
}

const acpStderrTailBytes = 8 << 10

// acpStderrTail keeps the last few KiB of adapter stderr for diagnostics.
// It is never persisted or returned to clients; only redacted log summaries.
type acpStderrTail struct {
	mu  sync.Mutex
	buf []byte
}

func (t *acpStderrTail) append(data []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, data...)
	if over := len(t.buf) - acpStderrTailBytes; over > 0 {
		t.buf = append([]byte(nil), t.buf[over:]...)
	}
}

// summary returns the last non-empty stderr lines, redacted and bounded.
func (t *acpStderrTail) summary() string {
	t.mu.Lock()
	raw := string(t.buf)
	t.mu.Unlock()
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	lines := []string{}
	for _, line := range strings.Split(strings.ToValidUTF8(raw, ""), "\n") {
		line = strings.TrimSpace(line)
		// Docker platform warnings are noise for authentication diagnostics.
		if line == "" || strings.HasPrefix(line, "WARNING: The requested image's platform") {
			continue
		}
		lines = append(lines, line)
	}
	if len(lines) > 20 {
		lines = lines[len(lines)-20:]
	}
	out := acpRedactSecrets(strings.Join(lines, " | "))
	if len(out) > 2000 {
		out = "…" + strings.ToValidUTF8(out[len(out)-2000:], "")
	}
	return out
}

// finishACPAuthFailure returns false only if a writer may still be running or
// its claim could not be released. The caller must then retain both claims.
func (h *handler) finishACPAuthFailure(ctx context.Context, w http.ResponseWriter, live *acpLiveRuntime, operation, method string, exec *resolvedExecution, token string, err error) bool {
	// Admission, snapshot persistence and reopening a session are outside
	// the credential RPC. Only losing that RPC's reply can strand a writer.
	step := acpAuthStep(err)
	lost := (step == "authenticate" || step == "logout") && !live.authOutcomeDefinite(ctx, err)
	logACPAuthFailure(live, operation, method, exec.nodeID, err, !lost)
	if lost {
		// A confirmed container removal permits a fresh account check. It
		// cannot tell us whether the adapter completed the original request.
		if stopped, _ := live.closeQuiesced(errors.New("ACP " + operation + " interrupted")); !stopped {
			return false
		}
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if releaseErr := h.releaseACPAuthLock(cleanup, live.tenantID, exec.spaceID, live.profileID, token); releaseErr != nil {
		slog.Warn("ACP authentication lock release failed", "profile", live.profileID, "space", exec.spaceID, "error", acpErrorText(releaseErr.Error()))
		return false
	}
	if lost || errors.Is(err, errACPAuthLockLost) {
		writeACPAuthError(w, err, "ACP "+operation+" interrupted; reconnect to check the account before retrying")
	} else {
		writeACPAuthFailed(w, operation, err)
	}
	return true
}

// acpAuthMethodType reads a method's type from "type" or "_meta.type"; some
// adapters (Qwen Code) only mark terminal logins in _meta.
func acpAuthMethodType(method map[string]any) string {
	if kind, _ := method["type"].(string); kind != "" {
		return kind
	}
	meta, _ := method["_meta"].(map[string]any)
	kind, _ := meta["type"].(string)
	return kind
}

// acpAuthMethodsWithTypes returns methods with an explicit type. A type the
// adapter declares elsewhere (keyed by method id, e.g. from an auth-required
// error) wins over a missing one, never over an explicit initialize type.
func acpAuthMethodsWithTypes(methods []any, known map[string]string) []any {
	out := make([]any, 0, len(methods))
	for _, raw := range methods {
		method, ok := raw.(map[string]any)
		if !ok {
			out = append(out, raw)
			continue
		}
		kind := acpAuthMethodType(method)
		if id, _ := method["id"].(string); kind == "" && known[id] != "" {
			kind = known[id]
		}
		if kind != "" && method["type"] != kind {
			copied := make(map[string]any, len(method)+1)
			for key, value := range method {
				copied[key] = value
			}
			copied["type"] = kind
			method = copied
		}
		out = append(out, method)
	}
	return out
}

// refineAuthMethods applies method types an auth-required error carries.
// Kimi Code advertises "login" untyped in initialize but as a terminal method
// in session/new's error data; treating it as an agent RPC hangs until timeout
// and quarantines the profile as an unknown credential write.
func (rt *acpLiveRuntime) refineAuthMethods(err error) {
	var rpcErr *acpRPCError
	if !errors.As(err, &rpcErr) || !acpAuthRequired(err) || len(rpcErr.Data) == 0 {
		return
	}
	var data struct {
		AuthMethods []map[string]any `json:"authMethods"`
	}
	if json.Unmarshal(rpcErr.Data, &data) != nil || len(data.AuthMethods) == 0 {
		return
	}
	known := map[string]string{}
	for _, method := range data.AuthMethods {
		if id, _ := method["id"].(string); id != "" {
			if kind := acpAuthMethodType(method); kind != "" {
				known[id] = kind
			}
		}
	}
	if len(known) == 0 {
		return
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if methods, ok := rt.state["authMethods"].([]any); ok {
		rt.state["authMethods"] = acpAuthMethodsWithTypes(methods, known)
	}
}

// setRouteWarning surfaces a Zakura route override that did not take effect.
// It stays in the runtime snapshot (routeWarning) and the server log rather
// than letting the agent silently run on its own credentials or models.
func (rt *acpLiveRuntime) setRouteWarning(message string) {
	rt.mu.Lock()
	rt.state["routeWarning"] = message
	rt.mu.Unlock()
	slog.Warn("ACP Zakura route not applied", "tenant", rt.tenantID, "space", rt.spaceID, "session", rt.sid, "profile", rt.profileID, "image", rt.adapterImage, "warning", message)
}

// flagZakuraRouteNotApplied is called when a routed agent still demands its
// own sign-in: the gateway key/base URL override was not accepted, so signing
// in with the agent's account would bypass Zakura.
func (rt *acpLiveRuntime) flagZakuraRouteNotApplied() {
	if !rt.zakuraRouted {
		return
	}
	rt.setRouteWarning("Zakura route did not take effect: the agent still requires its own sign-in, so the Zakura gateway key and base URL were not accepted; signing in with the agent's own account bypasses Zakura")
	if tail := rt.stderr.summary(); tail != "" {
		slog.Warn("ACP Zakura route stderr", "profile", rt.profileID, "session", rt.sid, "stderr", tail)
	}
}
