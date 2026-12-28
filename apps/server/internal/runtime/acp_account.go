// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"net/http"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

// initialize may contain environment, account and credential details. Keep only
// an explicit boolean on this process. An advertised method is normally a
// capability, NOT evidence of an account (and an empty list is not success).
func acpInitialAccount(profile string, init map[string]any) *bool {
	meta, _ := init["_meta"].(map[string]any)
	account, _ := meta["account"].(map[string]any)
	for _, fields := range []map[string]any{account, meta} {
		for _, key := range []string{"signedIn", "signed_in", "authenticated"} {
			if value, ok := fields[key].(bool); ok {
				return &value
			}
		}
	}
	if profile == "grok" {
		// Grok validates its cached login at startup. A fresh HOME reports
		// defaultAuthMethodId: null with grok.com as the interactive method.
		if method, ok := meta["defaultAuthMethodId"]; ok {
			switch method {
			case nil, "grok.com", "cached_token":
				signedIn := method == "cached_token"
				return &signedIn
			}
		}
	}
	return nil
}

// Account checks never consult the last persisted session snapshot or the
// result of an earlier login. In particular state=idle alone cannot establish
// that an Agent is signed in, nor can the default authenticated=false.
func (rt *acpLiveRuntime) accountSignedIn() *bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.retired.Load() || rt.retiring.Load() || rt.isClosed() {
		return nil
	}
	signedIn := false
	if rt.state["authRequired"] == true || rt.state["state"] == "auth_required" {
		return &signedIn
	}
	if rt.state["authenticated"] == true {
		signedIn = true
		return &signedIn
	}
	return rt.initialAccount
}

// POST rather than a cacheable GET: a fresh check runs initialize on a new
// process under the caller's identity. Do not start a model turn, repeat an
// authenticate, read credential files, or lift a writer quarantine here.
func (h *handler) checkACPAccount(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	key, err := h.loginScope(r)
	if err != nil {
		statusErr(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), acpLoginHandshake)
	defer cancel()
	var live *acpLiveRuntime
	if r.URL.Query().Get("refresh") == "1" {
		live, err = h.reconnectACP(ctx, principal(r), key.agent, key.sid)
	} else {
		live, err = h.acp.ensure(ctx, key.tenant, key.agent, key.sid)
	}
	if err != nil {
		writeACPAuthError(w, err, "Unable to check ACP sign-in")
		return
	}
	if live.spaceID != key.space || live.validateWorkspace(ctx) != nil {
		statusErr(w, ErrNotFound)
		return
	}
	if runner, err := h.hub.get(live.runner.nodeID); err != nil || runner != live.runner {
		writeACPAuthError(w, err, "ACP runtime changed")
		return
	}
	if !live.beginOperation() {
		writeACPAuthError(w, errACPRuntimeBusy, "")
		return
	}
	defer live.endOperation()
	state := live.snapshot()
	// Terminal descriptors can carry env and command arguments. Only return the
	// fields needed to offer the same login options after a fresh initialize.
	methods, _ := state["authMethods"].([]any)
	options := make([]map[string]string, 0, len(methods))
	for _, raw := range methods {
		method, _ := raw.(map[string]any)
		id, _ := method["id"].(string)
		if id == "" {
			continue
		}
		option := map[string]string{"id": id, "name": id}
		for _, key := range []string{"name", "type", "description"} {
			if text, ok := method[key].(string); ok && text != "" {
				option[key] = text
			}
		}
		options = append(options, option)
	}
	state["authMethods"] = options
	if text, ok := state["error"].(string); ok {
		state["error"] = acpErrorText(text)
	}
	// The raw snapshot defaults authenticated to false even when no account
	// information was provided. Expose exactly one, nullable account signal.
	delete(state, "authenticated")
	httpx.JSON(w, http.StatusOK, map[string]any{"signedIn": live.accountSignedIn(), "runtime": state})
}
