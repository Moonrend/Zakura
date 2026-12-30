// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strings"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
	"github.com/go-chi/chi/v5"
)

type approvalScopeConfig struct {
	Scope             string   `json:"scope"`
	AutoAllowReadOnly *bool    `json:"autoAllowReadOnly,omitempty"`
	SafeTools         []string `json:"safeTools"`
	DangerousTools    []string `json:"dangerousTools"`
}

func parseSpaceApprovalConfig(raw json.RawMessage, fallback string) (toolApprovalConfig, error) {
	if fallback == "" {
		fallback = "allow_all"
	}
	defaultAutoAllow := true
	cfg := toolApprovalConfig{
		Policy: fallback,
		Scope: approvalScopeConfig{
			Scope:             "risky",
			AutoAllowReadOnly: &defaultAutoAllow,
			SafeTools:         []string{},
			DangerousTools:    []string{},
		},
	}
	var root struct {
		Approvals json.RawMessage `json:"approvals"`
	}
	if len(raw) > 0 && string(raw) != "null" {
		if json.Unmarshal(raw, &root) != nil {
			return cfg, errors.New("invalid Space approval configuration")
		}
	}
	if len(root.Approvals) > 0 && string(root.Approvals) != "null" {
		var wire struct {
			Policy            *string           `json:"policy"`
			Scope             *string           `json:"scope"`
			AutoAllowReadOnly *bool             `json:"autoAllowReadOnly"`
			SafeTools         []string          `json:"safeTools"`
			DangerousTools    []string          `json:"dangerousTools"`
			Rules             []approvalRule    `json:"rules"`
			AlwaysAllow       []string          `json:"alwaysAllow"`
			AlwaysDeny        []string          `json:"alwaysDeny"`
			AI                *approvalAIConfig `json:"aiGate"`
			Timeout           *int              `json:"askTimeoutSeconds"`
		}
		if err := json.Unmarshal(root.Approvals, &wire); err != nil {
			return cfg, errors.New("invalid Space approval configuration")
		}
		if wire.Policy != nil {
			cfg.Policy = *wire.Policy
		}
		if wire.Scope != nil {
			cfg.Scope.Scope = *wire.Scope
		}
		if wire.AutoAllowReadOnly != nil {
			v := *wire.AutoAllowReadOnly
			cfg.Scope.AutoAllowReadOnly = &v
		}
		if wire.SafeTools != nil {
			cfg.Scope.SafeTools = wire.SafeTools
		}
		if wire.DangerousTools != nil {
			cfg.Scope.DangerousTools = wire.DangerousTools
		}
		cfg.Rules = wire.Rules
		cfg.AlwaysAllow = wire.AlwaysAllow
		cfg.AlwaysDeny = wire.AlwaysDeny
		if wire.AI != nil {
			cfg.AI = *wire.AI
		}
		cfg.Timeout = wire.Timeout
	}
	if cfg.Policy == "ask" {
		cfg.Policy = "always_ask"
	}
	switch cfg.Policy {
	case "allow_all", "always_ask", "ai":
	default:
		return cfg, errors.New("tool approval policy is invalid")
	}
	if cfg.Scope.Scope != "risky" && cfg.Scope.Scope != "all" {
		return cfg, errors.New("approval scope must be risky or all")
	}
	for _, list := range [][]string{cfg.Scope.SafeTools, cfg.Scope.DangerousTools} {
		if len(list) > 100 {
			return cfg, errors.New("at most 100 tool matchers are allowed")
		}
		for _, matcher := range list {
			if strings.TrimSpace(matcher) == "" || len(matcher) > 256 {
				return cfg, errors.New("invalid approval tool matcher")
			}
		}
	}
	for _, rule := range cfg.Rules {
		if strings.TrimSpace(rule.Matcher) == "" || (rule.Action != "allow" && rule.Action != "deny" && rule.Action != "ask") {
			return cfg, errors.New("tool approval rule is invalid")
		}
	}
	if cfg.Timeout != nil && (*cfg.Timeout < 0 || *cfg.Timeout > 86400) {
		return cfg, errors.New("tool approval timeout is invalid")
	}
	if cfg.AI.Scope != "" && cfg.AI.Scope != "inherit" && cfg.AI.Scope != "risky" && cfg.AI.Scope != "all" {
		return cfg, errors.New("tool approval AI scope is invalid")
	}
	if n := cfg.AI.ConfidenceThreshold; n != nil && (math.IsNaN(*n) || *n < 0 || *n > 1) {
		return cfg, errors.New("tool approval confidence is invalid")
	}
	return cfg, nil
}

func publicSpaceApprovalConfig(rawSpaceConfig json.RawMessage, cfg toolApprovalConfig) map[string]any {
	autoAllow := true
	if cfg.Scope.AutoAllowReadOnly != nil {
		autoAllow = *cfg.Scope.AutoAllowReadOnly
	}
	safeTools := cfg.Scope.SafeTools
	if safeTools == nil {
		safeTools = []string{}
	}
	dangerousTools := cfg.Scope.DangerousTools
	if dangerousTools == nil {
		dangerousTools = []string{}
	}
	out := map[string]any{
		"policy":            cfg.Policy,
		"scope":             cfg.Scope.Scope,
		"autoAllowReadOnly": autoAllow,
		"safeTools":         safeTools,
		"dangerousTools":    dangerousTools,
	}
	if len(cfg.Rules) > 0 {
		out["rules"] = cfg.Rules
	}
	if len(cfg.AlwaysAllow) > 0 {
		out["alwaysAllow"] = cfg.AlwaysAllow
	}
	if len(cfg.AlwaysDeny) > 0 {
		out["alwaysDeny"] = cfg.AlwaysDeny
	}
	if cfg.Timeout != nil {
		out["askTimeoutSeconds"] = *cfg.Timeout
	}
	if approvals := nestedMap(configMap(rawSpaceConfig), "approvals"); len(approvals) > 0 {
		if rawGate, ok := approvals["aiGate"].(map[string]any); ok && len(rawGate) > 0 {
			gate := make(map[string]any, len(rawGate))
			for k, v := range rawGate {
				gate[k] = v
			}
			redactApprovalGate(gate)
			if len(gate) > 0 {
				out["aiGate"] = gate
			}
		}
	}
	return out
}

// Only known native read operations are trusted by default. MCP tool names and
// arbitrary commands do not establish read-only semantics; users can opt them in.
func approvalReadOnlyTool(name string) bool {
	switch strings.TrimPrefix(name, "re_") {
	case "fs_read", "fs_list", "web_search", "web_fetch", "tool_search", "list_computers", "list_skills", "read_skill", "memory_search",
		"list_sessions", "search_sessions", "get_messages", "list_routines", "list_automation_runs", "chat_skip", "chat_react",
		"Read", "Glob", "Grep", "WebSearch", "WebFetch", "fs/read_text_file", "terminal/output", "terminal/wait_for_exit":
		return true
	}
	return false
}

func (c toolApprovalConfig) dangerousTool(name string, args json.RawMessage) bool {
	for _, matcher := range c.Scope.DangerousTools {
		if approvalMatcher(matcher, name, args) {
			return true
		}
	}
	return false
}

func (c toolApprovalConfig) needsAIReview(name string, args json.RawMessage) bool {
	scope := c.AI.Scope
	if scope == "" || scope == "inherit" {
		scope = c.Scope.Scope
	}
	if scope == "all" {
		return true
	}
	for _, matcher := range c.Scope.SafeTools {
		if approvalMatcher(matcher, name, args) {
			return false
		}
	}
	return !(c.Scope.AutoAllowReadOnly == nil || *c.Scope.AutoAllowReadOnly) || !approvalReadOnlyTool(name)
}

type automationApprovalBypassKey struct{}
type automationApprovalBypass struct{ tenant, agent, session, run string }

func (s *Service) effectiveApprovalConfig(ctx context.Context, a Agent, session, run, fallback string) (toolApprovalConfig, error) {
	space, err := s.store.GetSpace(ctx, a.TenantID, a.SpaceID)
	if err != nil {
		return toolApprovalConfig{}, err
	}
	cfg, err := parseSpaceApprovalConfig(space.Config, fallback)
	if err == nil && cfg.Policy == "ai" && (cfg.AI.Provider == "jev" || cfg.AI.Provider == "") && cfg.AI.LLMModel == "" && cfg.AI.RouteID == "" && cfg.AI.RouteAlias == "" {
		cfg.AI.RouteID = spaceModelSelector(gwMap(catalogMetaJSON(string(space.Config))["cloud"]), "evaluation")
	}
	if err == nil && cfg.Policy == "allow_all" && session != "" {
		sess, e := s.store.GetSession(ctx, a.TenantID, a.ID, session)
		if e != nil {
			return cfg, e
		}
		var origin struct {
			Platform string `json:"platform"`
			Review   bool   `json:"botAutoReview"`
		}
		_ = json.Unmarshal(sess.Origin, &origin)
		cfg.BotReview = origin.Platform == "zakurabot" && origin.Review
	}
	if bypass, ok := ctx.Value(automationApprovalBypassKey{}).(automationApprovalBypass); ok {
		cfg.BypassAlwaysAsk = bypass == (automationApprovalBypass{a.TenantID, a.ID, session, run}) && run != ""
	}
	return cfg, err
}

func isAllowedSpaceApprovalKey(key string) bool {
	switch key {
	case "policy", "scope", "autoAllowReadOnly", "safeTools", "dangerousTools",
		"rules", "alwaysAllow", "alwaysDeny", "aiGate", "askTimeoutSeconds":
		return true
	}
	return false
}

func (h *handler) spaceApprovalConfig(w http.ResponseWriter, r *http.Request) {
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
	if r.Method == http.MethodPut && !interactiveCan(p, perm.ApprovalsManage) {
		httpx.PermissionDenied(w, perm.ApprovalsManage)
		return
	}
	space, err := h.store.GetSpace(r.Context(), p.TenantID, id)
	if err != nil {
		statusErr(w, err)
		return
	}
	rawCfg := space.Config
	cfg, err := parseSpaceApprovalConfig(rawCfg, "allow_all")
	if r.Method == http.MethodPut {
		var patch map[string]any
		if httpx.DecodeJSON(r, &patch) != nil || patch == nil {
			httpx.Error(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		for key := range patch {
			if !isAllowedSpaceApprovalKey(key) {
				httpx.Error(w, http.StatusBadRequest, "unsupported approval setting")
				return
			}
		}
		if gate, ok := patch["aiGate"].(map[string]any); ok {
			delete(gate, "jevMigrationEnc")
			delete(gate, "jevMigrationPending")
		}
		committed, mutateErr := h.store.mutateSpaceConfig(r.Context(), p.TenantID, id, func(current map[string]any) error {
			encrypted, _ := spaceApprovalGate(current, false)["jevMigrationEnc"].(string)
			mergeConfigPatch(current, map[string]any{"approvals": patch})
			preserveSpaceApprovalMigration(current, encrypted)
			if err := protectSpaceApprovals(h.deps.Secret, p.TenantID, id, current); err != nil {
				return err
			}
			var validation error
			rawCfg = rawJSON(current)
			cfg, validation = parseSpaceApprovalConfig(rawCfg, "allow_all")
			return validation
		})
		if mutateErr != nil {
			httpx.Error(w, http.StatusBadRequest, mutateErr.Error())
			return
		}
		rawCfg = rawJSON(committed)
		if enforceErr := h.acp.enforceApprovalPolicies(p.TenantID, "", id); enforceErr != nil {
			statusErr(w, enforceErr)
			return
		}
	}
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	httpx.JSON(w, http.StatusOK, publicSpaceApprovalConfig(rawCfg, cfg))
}
