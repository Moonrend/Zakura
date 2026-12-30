// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/agent/transport"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
	"github.com/go-chi/chi/v5"
)

// ACP installations and credentials belong to the Space, not to an arbitrary
// Agent used to reach its workspace. Old Agent routes are compatibility aliases.
func (h *handler) acpSpace(ctx context.Context, tenant, agent, space string) (Space, map[string]any, error) {
	var legacy map[string]any
	if agent != "" {
		a, cfg, err := h.agentConfig(ctx, tenant, agent)
		if err != nil {
			return Space{}, nil, err
		}
		space = a.SpaceID
		legacy, _ = cfg["acp"].(map[string]any)
	}
	s, err := h.store.GetSpace(ctx, tenant, space)
	if err != nil {
		return Space{}, nil, err
	}
	cfg := map[string]any{}
	if len(s.Config) > 0 && string(s.Config) != "null" {
		if err = json.Unmarshal(s.Config, &cfg); err != nil {
			return Space{}, nil, errors.New("space configuration is invalid JSON")
		}
	}
	// Read legacy settings only until the Space has its own ACP section. Once
	// saved, sibling Agents all use the same canonical configuration.
	if _, exists := cfg["acp"]; !exists && legacy != nil {
		cfg["acp"] = legacy
	}
	return s, cfg, nil
}

func (h *handler) requestACPSpace(r *http.Request) (Space, map[string]any, error) {
	p := principal(r)
	if p.APIKey && p.AgentID != "" && (chi.URLParam(r, "spaceId") != "" || chi.URLParam(r, "id") != p.AgentID) {
		return Space{}, nil, ErrNotFound
	}
	s, cfg, err := h.acpSpace(r.Context(), p.TenantID, chi.URLParam(r, "id"), chi.URLParam(r, "spaceId"))
	if err == nil {
		agent := chi.URLParam(r, "id")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			agent = ""
		}
		if httpx.AuthorizeResource(r.Context(), h.deps, p, s.ID, agent) != nil {
			return Space{}, nil, ErrNotFound
		}
	}
	return s, cfg, err
}

// mutateSpaceACP applies profile/install patches to the latest ACP section on
// every retry. Legacy Agent configuration is adopted only when no section exists.
func (h *handler) mutateSpaceACP(ctx context.Context, tenant, space string, legacy map[string]any, mutate func(map[string]any) (map[string]any, error)) (map[string]any, error) {
	var result map[string]any
	var unblock func()
	defer func() {
		if unblock != nil {
			unblock()
		}
	}()
	_, err := h.store.mutateSpaceConfig(ctx, tenant, space, func(cfg map[string]any) error {
		// A repeated callback means the previous CAS lost. Recompute the
		// affected profiles from the new base before attempting another write.
		if unblock != nil {
			unblock()
			unblock = nil
		}
		current, exists := cfg["acp"].(map[string]any)
		if !exists {
			current = map[string]any{}
			if legacy != nil {
				encoded, err := json.Marshal(legacy)
				if err != nil {
					return err
				}
				if err = json.Unmarshal(encoded, &current); err != nil {
					return err
				}
			}
		}
		before := parseACPConfig(current).Agents
		next, err := mutate(current)
		if err != nil {
			return err
		}
		changed := changedACPProfiles(tenant, space, before, parseACPConfig(next).Agents)
		if len(changed) != 0 {
			unblock, err = h.acp.drainProfiles(ctx, changed, nil)
			if err != nil {
				return err
			}
		}
		cfg["acp"] = next
		result = next
		return nil
	})
	if err == nil && h.acp != nil {
		// A new default is preloaded, an old one stopped, a changed one recycled.
		go h.acp.standbys().spaceChanged(tenant, space)
	}
	return result, err
}

// saveSpaceACP replaces the ACP section explicitly. Patch callers must use
// mutateSpaceACP so retries never replace fields from an outdated snapshot.
func (h *handler) saveSpaceACP(ctx context.Context, tenant, space string, acp map[string]any) error {
	_, err := h.mutateSpaceACP(ctx, tenant, space, nil, func(map[string]any) (map[string]any, error) {
		return acp, nil
	})
	return err
}

func acpConfigResponse(raw map[string]any) map[string]any {
	cfg := parseACPConfig(raw)
	return map[string]any{"config": scrubACPConfig(cfg), "profiles": acpCatalogForConfig(cfg)}
}

func acpRuntimeProfile(raw map[string]any, id string) (map[string]any, error) {
	cfg := parseACPConfig(raw)
	setup, ok := cfg.Agents[id]
	if !ok {
		return nil, ErrNotFound
	}
	if !setup.Enabled {
		return nil, errACPProfileDisabled
	}
	profile := acpProfileForSetup(setup)
	if reason, unsupported := acpZakuraRouteUnsupported[acpAdapterID(id)]; unsupported && setup.ModelProvider == "zakura" && setup.Command == "" {
		return nil, acpProfileInvalidError{profile.DisplayName + " cannot use the Zakura route: " + reason + "; switch it to its own API key or sign-in"}
	}
	if setup.ModelProvider == "zakura" && (setup.Managed["zakura_api_key"] == "" || setup.Managed["zakura_base_url"] == "") {
		return nil, acpProfileInvalidError{"ACP Zakura route requires a Space gateway key and base URL"}
	}
	if setup.Command == "" {
		if field := missingRequiredACPField(profile, setup); field != nil {
			return nil, acpProfileInvalidError{"ACP profile requires " + field.Label}
		}
	}
	for key, raw := range setup.Managed {
		if (key == "base_url" || key == "zakura_base_url") && raw != "" {
			if _, err := transport.BaseURL(strings.TrimSpace(raw)); err != nil {
				return nil, acpProfileInvalidError{"ACP provider requires a trusted HTTPS base URL"}
			}
		}
	}
	launch := resolveACPLaunch(profile, setup)
	if strings.TrimSpace(launch.Command) == "" {
		return nil, acpProfileInvalidError{"ACP profile command required"}
	}
	out := map[string]any{"id": id, "command": launch.Command, "args": launch.Args, "env": launch.Env, "displayName": profile.DisplayName, "forceHttpMcp": profile.ForceHTTPMcp, "setup": setup}
	if setup.Command == "" {
		out["image"] = acpAdapterImage(id, setup.PinnedVersion)
	}
	// Preserve explicitly configured device OAuth endpoints from legacy profiles.
	for _, section := range []string{"profiles", "agents"} {
		entries, _ := raw[section].(map[string]any)
		rec, _ := entries[id].(map[string]any)
		for _, key := range []string{"deviceAuthorizationUrl", "tokenUrl", "clientId", "scope"} {
			if value, exists := rec[key]; exists {
				out[key] = value
			}
		}
	}
	return out, nil
}

const acpManagedKeyPrefix = "zak_acp_"

// acpZakuraRouteUnsupported lists built-in adapters verified (real CLI runs)
// to ignore every Zakura override. Launching them routed would send the Space
// gateway key to the vendor, so they fail explicitly instead.
var acpZakuraRouteUnsupported = map[string]string{
	// fx 0.0.7 speaks only Vercel's AI Gateway language-model protocol and
	// accepts endpoint overrides only on loopback http.
	"fx": "fx only talks to Vercel AI Gateway and ignores custom base URLs",
}

func acpSetupRunsInContainer(s Space, setup acpSetup) bool {
	return strings.TrimSpace(setup.Command) == "" || s.WorkspaceKind != "host"
}

func isACPLoopbackHost(host string) bool {
	return strings.EqualFold(host, "localhost") || host == "127.0.0.1" || host == "::1" || host == "0.0.0.0"
}

var (
	errACPPublicURLMissing  = errors.New("PUBLIC_BASE_URL is not configured")
	errACPPublicURLInsecure = errors.New("PUBLIC_BASE_URL must be an https URL reachable from the runner")
)

// acpRunnerReachableBaseURL is PublicURL as an ACP adapter reaches it, shared by
// the Zakura model route and the Zakura MCP gateway. A containerized adapter
// needs https. The only exception is the local dev listener (ZAKURA_DEV_HTTP)
// on loopback, which Docker Desktop and OrbStack forward to the host through
// host.docker.internal. Host-mode adapters keep the loopback address.
func acpRunnerReachableBaseURL(publicURL string, containerAdapter, devHTTP bool) (*url.URL, error) {
	trimmed := strings.TrimSpace(publicURL)
	if trimmed == "" {
		return nil, errACPPublicURLMissing
	}
	u, err := transport.BaseURL(trimmed)
	if err != nil {
		return nil, errACPPublicURLInsecure
	}
	loopback := isACPLoopbackHost(u.Hostname())
	if containerAdapter && u.Scheme != "https" && !(devHTTP && u.Scheme == "http" && loopback) {
		return nil, errACPPublicURLInsecure
	}
	if containerAdapter && loopback {
		if port := u.Port(); port != "" {
			u.Host = net.JoinHostPort("host.docker.internal", port)
		} else {
			u.Host = "host.docker.internal"
		}
	}
	return u, nil
}

func acpZakuraGatewayBaseURL(publicURL string, containerAdapter, devHTTP bool) string {
	u, err := acpRunnerReachableBaseURL(publicURL, containerAdapter, devHTTP)
	if err != nil {
		return ""
	}
	u.RawQuery, u.Fragment = "", ""
	base := strings.TrimRight(u.String(), "/")
	if !strings.HasSuffix(base, "/v1") {
		base += "/v1"
	}
	return base
}

func (h *handler) acpManagedGatewayKeyActive(ctx context.Context, tenant, spaceID, rawKey string) bool {
	key := strings.TrimSpace(rawKey)
	if key == "" || isMaskedACPSecret(key) {
		return false
	}
	if !strings.HasPrefix(key, "zak_") {
		return true
	}
	sum := sha256.Sum256([]byte(key))
	var scopes string
	now := h.store.now().UTC().Format(time.RFC3339Nano)
	err := h.deps.DB.QueryRowContext(ctx, h.deps.Rebind(`SELECT scopes FROM api_keys WHERE key_hash=? AND tenant_id=? AND space_id=? AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>?)`), hex.EncodeToString(sum[:]), tenant, spaceID, now).Scan(&scopes)
	if err != nil {
		return false
	}
	return apiKeyScopeAllows(httpx.Principal{APIKey: true, SpaceID: spaceID, APIKeyScopes: scopes}, "gateway", "gateway:chat")
}

func (h *handler) mintSpaceACPGatewayKey(ctx context.Context, tenant, spaceID, userID string) (string, error) {
	var secretBytes [32]byte
	if _, err := rand.Read(secretBytes[:]); err != nil {
		return "", err
	}
	rawKey := acpManagedKeyPrefix + base64.RawURLEncoding.EncodeToString(secretBytes[:])
	sum := sha256.Sum256([]byte(rawKey))
	prefix := rawKey
	if len(prefix) > 12 {
		prefix = prefix[:12]
	}
	var owner any
	if strings.TrimSpace(userID) != "" {
		var exists int
		if err := h.deps.DB.QueryRowContext(ctx, h.deps.Rebind(`SELECT 1 FROM users WHERE id=?`), userID).Scan(&exists); err == nil && exists == 1 {
			owner = userID
		}
	}
	err := h.deps.Gorm.WithContext(ctx).Table("api_keys").Create(map[string]any{
		"id":           h.store.id(),
		"tenant_id":    tenant,
		"user_id":      owner,
		"agent_id":     nil,
		"space_id":     spaceID,
		"name":         "acp:zakura-gateway",
		"key_prefix":   prefix,
		"key_hash":     hex.EncodeToString(sum[:]),
		"scopes":       `["gateway"]`,
		"expires_at":   nil,
		"last_used_at": nil,
		"revoked_at":   nil,
		"created_at":   runtimeTimeString(h.store.now()),
	}).Error
	if err != nil {
		return "", err
	}
	return rawKey, nil
}

func acpSetupCanAutoZakuraRoute(setup acpSetup) bool {
	if strings.TrimSpace(setup.Command) != "" {
		return true
	}
	return acpProfileForSetup(setup).SupportsZakuraRoute
}

func acpSetupNeedsZakuraRouteFallback(setup acpSetup) bool {
	// Only repair pre-account profiles. A new native account may still be
	// waiting for its key and must never silently use the Space gateway.
	if acpAdapterID(setup.ID) != setup.ID {
		return false
	}
	if !setup.Enabled || strings.TrimSpace(setup.Command) != "" || setup.ModelProvider != "native" || setup.SetupMode != "api_key" {
		return false
	}
	if acpHasNativeCredentials(setup) {
		return false
	}
	return acpProfileForSetup(setup).SupportsZakuraRoute
}

func (h *handler) ensureSpaceACPZakuraRoutes(ctx context.Context, actor httpx.Principal, s Space, parsed *acpConfig) (bool, error) {
	hasZakuraRoute := false
	for _, setup := range parsed.Agents {
		if setup.ModelProvider == "zakura" && acpSetupCanAutoZakuraRoute(setup) {
			hasZakuraRoute = true
			break
		}
	}
	if !hasZakuraRoute {
		return false, nil
	}
	sharedManagedKey := ""
	for _, candidate := range parsed.Agents {
		k := strings.TrimSpace(candidate.Managed["zakura_api_key"])
		if strings.HasPrefix(k, acpManagedKeyPrefix) && h.acpManagedGatewayKeyActive(ctx, s.TenantID, s.ID, k) {
			sharedManagedKey = k
			break
		}
	}
	canMint := !actor.APIKey || (actor.SpaceID == "" && actor.AgentID == "")
	changed := false
	for id, setup := range parsed.Agents {
		if setup.ModelProvider != "zakura" || !acpSetupCanAutoZakuraRoute(setup) {
			continue
		}
		if setup.Managed == nil {
			setup.Managed = map[string]string{}
		}
		key := strings.TrimSpace(setup.Managed["zakura_api_key"])
		if !h.acpManagedGatewayKeyActive(ctx, s.TenantID, s.ID, key) {
			if sharedManagedKey == "" && canMint {
				userID := ""
				if !actor.APIKey {
					userID = actor.UserID
				}
				minted, err := h.mintSpaceACPGatewayKey(ctx, s.TenantID, s.ID, userID)
				if err != nil {
					return false, err
				}
				sharedManagedKey = minted
			}
			if sharedManagedKey != "" {
				setup.Managed["zakura_api_key"] = sharedManagedKey
				key = sharedManagedKey
				changed = true
			}
		}
		expectedBaseURL := acpZakuraGatewayBaseURL(h.deps.PublicURL, acpSetupRunsInContainer(s, setup), h.deps.DevHTTP)
		baseURL := strings.TrimSpace(setup.Managed["zakura_base_url"])
		if expectedBaseURL != "" && baseURL != expectedBaseURL {
			setup.Managed["zakura_base_url"] = expectedBaseURL
			changed = true
		}
		parsed.Agents[id] = setup
	}
	return changed, nil
}

func (h *handler) healSpaceACPZakuraRoute(ctx context.Context, s Space, cfg map[string]any, id string) (map[string]any, error) {
	raw := acpMap(cfg)
	parsed := parseACPConfig(raw)
	setup, ok := parsed.Agents[id]
	if !ok || !setup.Enabled {
		return raw, nil
	}
	fallback := acpSetupNeedsZakuraRouteFallback(setup)
	if setup.ModelProvider != "zakura" && !fallback {
		return raw, nil
	}
	if setup.ModelProvider == "zakura" && !acpSetupCanAutoZakuraRoute(setup) {
		return raw, nil
	}
	expectedBaseURL := acpZakuraGatewayBaseURL(h.deps.PublicURL, acpSetupRunsInContainer(s, setup), h.deps.DevHTTP)
	key := strings.TrimSpace(setup.Managed["zakura_api_key"])
	baseURL := strings.TrimSpace(setup.Managed["zakura_base_url"])
	keyActive := h.acpManagedGatewayKeyActive(ctx, s.TenantID, s.ID, key)
	needsBaseURL := expectedBaseURL != "" && baseURL != expectedBaseURL
	if !fallback && keyActive && !needsBaseURL {
		return raw, nil
	}
	if fallback && expectedBaseURL == "" && baseURL == "" {
		return raw, nil
	}
	actor, _ := httpx.PrincipalFrom(ctx)
	next, err := h.mutateSpaceACP(ctx, s.TenantID, s.ID, raw, func(previous map[string]any) (map[string]any, error) {
		current := parseACPConfig(previous)
		curSetup, exists := current.Agents[id]
		if !exists || !curSetup.Enabled {
			return previous, nil
		}
		upgraded := false
		if acpSetupNeedsZakuraRouteFallback(curSetup) {
			curSetup.ModelProvider = "zakura"
			current.Agents[id] = curSetup
			upgraded = true
		}
		if _, err := h.ensureSpaceACPZakuraRoutes(ctx, actor, s, &current); err != nil {
			return nil, err
		}
		if upgraded {
			after := current.Agents[id]
			if strings.TrimSpace(after.Managed["zakura_api_key"]) == "" || strings.TrimSpace(after.Managed["zakura_base_url"]) == "" {
				return previous, nil
			}
		}
		return acpConfigJSON(current, previous), nil
	})
	if err != nil {
		return nil, err
	}
	return next, nil
}

func (h *handler) requestACPProfile(r *http.Request) (Space, map[string]any, error) {
	s, cfg, err := h.requestACPSpace(r)
	if err != nil {
		return Space{}, nil, err
	}
	acp, err := h.healSpaceACPZakuraRoute(r.Context(), s, cfg, chi.URLParam(r, "profileId"))
	if err != nil {
		return Space{}, nil, err
	}
	profile, err := acpRuntimeProfile(acp, chi.URLParam(r, "profileId"))
	return s, profile, err
}

func (h *handler) registerSpaceACP(r chi.Router) {
	r.Get("/spaces/{spaceId}/acp/config", h.getACPConfig)
	r.Put("/spaces/{spaceId}/acp/config", gated(perm.AgentsManage, h.putACPConfig))
	r.Put("/spaces/{spaceId}/acp/agents/{profileId}", gated(perm.AgentsManage, h.putACPProfile))
	r.Delete("/spaces/{spaceId}/acp/agents/{profileId}", gated(perm.AgentsManage, h.deleteACPProfile))
	r.Post("/spaces/{spaceId}/acp/agents/{profileId}/probe", gated(perm.AgentsManage, h.probeACPProfile))
	r.Post("/spaces/{spaceId}/acp/agents/{profileId}/install", gated(perm.AgentsManage, h.installACPProfile))
	r.Get("/spaces/{spaceId}/acp/installs", h.acpInstalls)
	r.Get("/spaces/{spaceId}/acp/adapters", h.acpAdapters)
	r.Post("/spaces/{spaceId}/acp/adapters/{registryId}/install", gated(perm.AgentsManage, h.installACPAdapter))
	r.Post("/spaces/{spaceId}/acp/adapters/{registryId}/adopt", gated(perm.AgentsManage, h.adoptACPAdapter))
	r.Delete("/spaces/{spaceId}/acp/adapters/{registryId}", gated(perm.AgentsManage, h.deleteACPAdapter))
	r.Post("/spaces/{spaceId}/acp/adapters/gc", gated(perm.AgentsManage, h.gcACPAdapters))
	r.Get("/spaces/{spaceId}/acp/agents/{profileId}/oauth/device", h.codexDeviceCurrent)
	r.Post("/spaces/{spaceId}/acp/agents/{profileId}/oauth/device/start", h.codexDeviceStart)
	r.Post("/spaces/{spaceId}/acp/agents/{profileId}/oauth/device/poll", h.codexDevicePoll)
	r.Post("/spaces/{spaceId}/acp/agents/{profileId}/oauth/device/cancel", h.codexDeviceCancel)
	r.Get("/spaces/{spaceId}/acp/agents/{profileId}/auth-recovery", h.getACPAuthRecovery)
	r.Post("/spaces/{spaceId}/acp/agents/{profileId}/auth-recovery/acknowledge", h.acknowledgeACPAuthRecovery)
}

func (h *handler) adoptACPAdapter(w http.ResponseWriter, r *http.Request) {
	s, cfg, err := h.requestACPSpace(r)
	if err != nil {
		statusErr(w, err)
		return
	}
	var body struct {
		Version string `json:"version"`
	}
	if httpx.DecodeJSON(r, &body) != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	id := chi.URLParam(r, "registryId")
	var profileID string
	for _, adapter := range acpCatalogOnce().Agents {
		if adapter.ID == id {
			profileID = adapter.ProfileID
			break
		}
	}
	if profileID == "" {
		statusErr(w, ErrNotFound)
		return
	}
	var setup acpSetup
	_, err = h.mutateSpaceACP(r.Context(), s.TenantID, s.ID, acpMap(cfg), func(acp map[string]any) (map[string]any, error) {
		parsed := parseACPConfig(acp)
		var exists bool
		setup, exists = parsed.Agents[profileID]
		if !exists {
			setup = parseACPSetup(profileID, nil, false)
		}
		setup.PinnedVersion = strings.TrimSpace(body.Version)
		parsed.Agents[profileID] = setup
		return acpConfigJSON(parsed, acp), nil
	})
	if err != nil {
		statusErr(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"id": id, "pinnedVersion": nullString(setup.PinnedVersion), "image": acpAdapterImage(profileID, setup.PinnedVersion)})
}
