// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

var acpLabelPattern = regexp.MustCompile(`^[\pL\pN][\pL\pN ._+-]{0,39}$`)

// Display hints only. Never use a decoded claim to authorize or select a HOME.
// Omit email domains and all credential fields.
func acpLoginLabel(fields map[string]json.RawMessage, identity string) string {
	if identity == "providers" {
		if len(fields) != 1 {
			return ""
		}
		for _, raw := range fields {
			var provider map[string]json.RawMessage
			if json.Unmarshal(raw, &provider) != nil {
				return ""
			}
			return acpLoginLabel(provider, "id-token")
		}
	}
	if identity != "id-token" && identity != "profile" {
		return ""
	}
	var tokens struct {
		ID string `json:"id_token"`
	}
	_ = json.Unmarshal(fields["tokens"], &tokens)
	if tokens.ID == "" {
		_ = json.Unmarshal(fields["id_token"], &tokens.ID)
	}
	sources := []map[string]json.RawMessage{fields}
	for _, key := range []string{"account", "user", "metadata"} {
		var nested map[string]json.RawMessage
		if json.Unmarshal(fields[key], &nested) == nil {
			sources = append(sources, nested)
		}
	}
	if parts := strings.Split(tokens.ID, "."); identity == "id-token" && len(parts) == 3 && len(parts[1]) < 32768 {
		raw, err := base64.RawURLEncoding.DecodeString(parts[1])
		var claims map[string]json.RawMessage
		if err == nil && json.Unmarshal(raw, &claims) == nil {
			sources = append(sources, claims)
		}
	}
	for _, source := range sources {
		for _, key := range []string{"username", "preferred_username", "login", "email", "name"} {
			var value string
			if json.Unmarshal(source[key], &value) != nil {
				continue
			}
			value, _, _ = strings.Cut(strings.TrimSpace(value), "@")
			if acpLabelPattern.MatchString(value) && !strings.HasPrefix(value, "sk-") && acpRedactSecrets(value) == value {
				return value
			}
		}
	}
	return ""
}

func (h *handler) acpHomeScope(runner *runnerSession, exec *resolvedExecution, actor, profile, mode string) string {
	var instance string
	var generation int64
	if exec.workspace != nil {
		instance, generation = exec.workspace.Target.InstanceID, exec.workspace.Target.Generation
	}
	return acpHomeMAC(h.deps.Secret, "scope", exec.computer.TenantID, exec.spaceID, actor, exec.nodeID, acpRunnerIncarnation(runner), exec.computer.ID, instance, generation, profile, mode)
}

// Keep provider identity scoped to the viewer. Only explicit aliases go into
// the shared Space configuration and survive a change of signed-in account.
func (h *handler) accountConfig(ctx context.Context, s Space, raw map[string]any) map[string]any {
	response := acpConfigResponse(raw)
	profiles := response["profiles"].([]acpPublicProfile)
	parsed := parseACPConfig(raw)
	actor := acpHomeActor(ctx, Session{})
	byScope := map[string]int{}
	var runner *runnerSession
	var exec *resolvedExecution
	var scopes []string
	for i, p := range profiles {
		setup := parsed.Agents[p.ID]
		if setup.DisplayName != "" || acpAdapterID(p.ID) == p.ID || setup.ModelProvider != "native" || (setup.SetupMode != "oauth" && setup.SetupMode != "self") {
			continue
		}
		if runner == nil {
			var err error
			runner, exec, err = h.acpSpaceRunner(ctx, s.TenantID, s.ID)
			if err != nil {
				return response
			}
		}
		scope := h.acpHomeScope(runner, exec, actor, p.ID, setup.SetupMode)
		byScope[scope] = i
		scopes = append(scopes, scope)
	}
	if len(scopes) == 0 {
		return response
	}
	var rows []struct {
		ScopeHash    string `gorm:"column:scope_hash"`
		AccountLabel string `gorm:"column:account_label"`
	}
	if err := h.deps.Gorm.WithContext(ctx).Table("acp_active_homes").Select("scope_hash,account_label").Where("scope_hash IN ?", scopes).Scan(&rows).Error; err != nil {
		return response
	}
	for _, row := range rows {
		if i, ok := byScope[row.ScopeHash]; ok && acpLabelPattern.MatchString(row.AccountLabel) {
			base, _ := acpBuiltinProfile(acpAdapterID(profiles[i].ID))
			profiles[i].DisplayName = base.DisplayName + " · " + row.AccountLabel
		}
	}
	return response
}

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
