// SPDX-License-Identifier: AGPL-3.0-or-later
package integrations

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
	internalruntime "github.com/Moonrend/Zakura/apps/server/internal/runtime"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func strPtr(v string) *string { return &v }

type MCPInstanceLifecycle interface {
	Start(context.Context, string, string) error
	Stop(context.Context, string, string) error
}

type handler struct {
	lifecycle      MCPInstanceLifecycle
	deps           *appdeps.Dependencies
	client         *http.Client
	runtimeStore   *internalruntime.Store
	runtimeService *internalruntime.Service
	deliverWake    chan struct{}
	emailPollWake  chan struct{}
}

func RegisterRoutes(r chi.Router, deps *appdeps.Dependencies, lifecycle ...MCPInstanceLifecycle) {
	registerRoutesWithClient(r, deps, newConnectorHTTPClient(), lifecycle...)
}

func registerRoutesWithClient(r chi.Router, deps *appdeps.Dependencies, client *http.Client, lifecycle ...MCPInstanceLifecycle) {
	h := &handler{
		deps:          deps,
		client:        client,
		deliverWake:   make(chan struct{}, 1),
		emailPollWake: make(chan struct{}, 1),
	}
	if len(lifecycle) > 0 {
		h.lifecycle = lifecycle[0]
	}
	if rt, ok := h.lifecycle.(interface {
		AgentRuntime() (*internalruntime.Store, *internalruntime.Service)
	}); ok {
		h.runtimeStore, h.runtimeService = rt.AgentRuntime()
	}
	if h.runtimeStore == nil {
		h.runtimeStore = internalruntime.NewStore(deps)
	}
	if h.runtimeService == nil {
		h.runtimeService = internalruntime.NewService(h.runtimeStore)
	}
	h.runtimeService.SetRemoteChannelHooks(h.onRemoteRunStart, h.onRemoteRunEnd, h.deliverRemoteChannelReply)
	r.Post("/api/connectors/{ref}/events", h.webhook)
	r.Handle("/api/remote-channels/{tenantId}/{bindingId}/webhook", http.HandlerFunc(h.remoteWebhook))
	r.Post("/api/email/inbound/{tenantId}", h.emailInbound)
	r.Post("/api/email/inbound/{tenantId}/{connectorId}", h.emailInbound)
	r.Post("/api/connectors/oauth/complete", h.oauthComplete)
	r.Group(func(api chi.Router) {
		api.Use(httpx.Auth(deps))
		api.Use(internalruntime.RequireAPIScope)
		api.Use(h.integrationResourceGuard)
		h.routes(api)
	})
	h.startDeliverer(deps.RunContext())
	h.startEmailPoller(deps.RunContext())
	go h.syncAllEnabledWebhooks(deps.RunContext())
	if err := h.seedEmailPackages(deps.RunContext()); err != nil {
		slog.Error("email package catalogue initialization failed", "error", err)
	}
}
func (h *handler) routes(r chi.Router) {
	r.Get("/api/connectors", h.listConnectors)
	r.Get("/api/connectors/profiles", h.listProfiles)
	r.Put("/api/connectors/profiles/{profileKey}", gated(perm.PluginsManage, h.putProfile))
	r.Delete("/api/connectors/profiles/{profileKey}", gated(perm.PluginsManage, h.deleteProfile))
	r.Get("/api/connectors/shared-oauth", h.sharedOAuth)
	r.Post("/api/connectors/{ref}/oauth/start", gated(perm.PluginsManage, h.oauthStart))
	r.Post("/api/connectors/{ref}/install", gated(perm.PluginsManage, h.install))
	r.Delete("/api/connectors/{ref}/installations/{agentId}", gated(perm.PluginsManage, h.uninstall))
	r.Get("/api/agents/{id}/connectors", h.listAgentConnectors)
	r.Put("/api/connectors/{id}/credentials", gated(perm.PluginsManage, h.updateCredentials))
	r.Put("/api/connectors/{ref}/settings", gated(perm.PluginsManage, h.putSettings))
	r.Post("/api/connectors/{ref}/send", h.send)
	r.Get("/api/connections", h.listConnections)
	r.Get("/api/connections/search", h.searchConnections)
	r.Get("/api/connections/sources", h.connectionSources)
	r.Get("/api/connections/packages", h.listPackages)
	r.Get("/api/connections/packages/{id}", h.getPackage)
	r.Post("/api/connections/packages/{id}/install", gated(perm.PluginsManage, h.installPackage))
	r.Post("/api/connections/{id}/bind", gated(perm.PluginsManage, h.bindConnection))
	r.Delete("/api/connections/{id}", gated(perm.PluginsManage, h.deleteConnection))
	r.Post("/api/connections/{id}/start", gated(perm.PluginsManage, h.startConnection))
	r.Post("/api/connections/{id}/stop", gated(perm.PluginsManage, h.stopConnection))
	r.Post("/api/connections/install", gated(perm.PluginsManage, h.installConnection))
	r.Post("/api/connections/sources", gated(perm.PluginsManage, h.createConnectionSource))
	r.Delete("/api/connections/sources/{id}", gated(perm.PluginsManage, h.deleteConnectionSource))
	r.Get("/api/providers", h.listProviderCatalog)
	h.registerChannels(r)
}
func (h *handler) now() time.Time {
	if h.deps.Clock != nil {
		return h.deps.Clock().UTC()
	}
	return time.Now().UTC()
}
func (h *handler) id() string {
	if h.deps.NewID != nil {
		return h.deps.NewID()
	}
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
func principal(r *http.Request) httpx.Principal { p, _ := httpx.PrincipalFrom(r.Context()); return p }
func writeErr(w http.ResponseWriter, e error) {
	if errors.Is(e, sql.ErrNoRows) || errors.Is(e, gorm.ErrRecordNotFound) || errors.Is(e, httpx.ErrResourceScope) {
		httpx.Error(w, 404, "Not found")
	} else {
		httpx.Error(w, 400, e.Error())
	}
}
func validRef(ref string) bool { _, ok := provider(ref); return ok }

func (h *handler) listConnectors(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	spaces, e := h.allowedSpaces(r)
	if e != nil {
		writeErr(w, e)
		return
	}
	for _, space := range spaces {
		if e = h.migrateSpaceConnectors(r.Context(), p.TenantID, space); e != nil {
			writeErr(w, e)
			return
		}
	}
	var installs []spaceConnectorInstallation
	if e := h.deps.Gorm.WithContext(r.Context()).Where("tenant_id = ? AND space_id IN ?", p.TenantID, spaces).Find(&installs).Error; e != nil {
		writeErr(w, e)
		return
	}
	installed := map[string]int{}
	for _, row := range installs {
		if row.Enabled {
			installed[canonicalRef(row.ConnectorRef)]++
		}
	}
	type profileState struct {
		scope   string
		label   string
		fields  []string
		enabled bool
	}
	profiles := map[string]profileState{}
	var prows []models.ConnectorAuthProfile
	if e := h.deps.Gorm.WithContext(r.Context()).
		Where("scope_key IN ?", []string{p.TenantID, "platform"}).
		Order(clause.OrderBy{Expression: clause.Expr{SQL: "CASE WHEN scope_key = ? THEN 0 ELSE 1 END", Vars: []any{p.TenantID}}}).
		Find(&prows).Error; e == nil {
		for _, row := range prows {
			if _, exists := profiles[row.ProfileKey]; exists {
				continue
			}
			fields := []string{}
			if raw, de := decrypt(h.deps.Secret, row.ScopeKey+":"+row.ProfileKey, row.ConfigEnc); de == nil {
				var cfg map[string]any
				if json.Unmarshal(raw, &cfg) == nil {
					for k, v := range cfg {
						if v != nil && v != "" {
							fields = append(fields, k)
						}
					}
				}
			}
			profiles[row.ProfileKey] = profileState{scope: row.ScopeKey, label: row.Label, fields: fields, enabled: row.Enabled}
		}
	}
	settingsByRef := map[string][]string{}
	for _, row := range installs {
		cfg, e := h.spaceEnvelope(row)
		if e != nil {
			continue
		}
		keys := []string{}
		for k, v := range cfg.Settings {
			if v != nil && !strings.HasPrefix(k, "oauth") {
				keys = append(keys, k)
			}
		}
		settingsByRef[row.ConnectorRef] = keys
	}
	items := make([]map[string]any, 0, len(providers))
	for _, x := range providers {
		st, ok := profiles[x.Auth.Profile]
		if !ok && strings.HasPrefix(x.Auth.Profile, "email-") {
			st, ok = profiles["email"]
		}
		fields := []string{}
		profileLabel := x.Auth.ProfileLabel
		if profileLabel == "" {
			profileLabel = x.Name
		}
		profileEnabled, ready := false, false
		var credentialSource any
		if ok {
			fields = st.fields
			if st.label != "" {
				profileLabel = st.label
			}
			profileEnabled = st.enabled
			ready = st.enabled
			if st.scope == p.TenantID {
				credentialSource = "tenant"
			}
		}
		status := "not_configured"
		if ready {
			status = "ready"
		}
		authSettings := x.Auth.Settings
		if authSettings == nil {
			authSettings = []AuthField{}
		}
		configuredSettings := settingsByRef[x.Ref]
		if configuredSettings == nil && strings.HasPrefix(x.Ref, "email-") {
			configuredSettings = settingsByRef["email"]
		}
		if configuredSettings == nil {
			configuredSettings = []string{}
		}
		auth := map[string]any{
			"kind": x.Auth.Kind, "profile": x.Auth.Profile, "profileLabel": x.Auth.ProfileLabel,
			"docsUrl": x.Auth.DocsURL, "fields": x.Auth.Fields, "settings": authSettings,
		}
		if x.Auth.AuthorizationEndpoint != "" {
			auth["authorizationEndpoint"] = x.Auth.AuthorizationEndpoint
		}
		if x.Auth.TokenEndpoint != "" {
			auth["tokenEndpoint"] = x.Auth.TokenEndpoint
		}
		if len(x.Auth.AuthorizeParams) > 0 {
			auth["authorizeParams"] = x.Auth.AuthorizeParams
		}
		if x.Auth.TokenField != "" {
			auth["tokenField"] = x.Auth.TokenField
		}
		if x.Auth.TokenHeader != "" {
			auth["tokenHeader"] = x.Auth.TokenHeader
		}
		if x.Auth.TokenScheme != "" {
			auth["tokenScheme"] = x.Auth.TokenScheme
		}
		installationViews := []map[string]any{}
		for _, row := range installs {
			if row.ConnectorRef == x.Ref {
				v := connectionView(row)
				v["enabled"] = row.Enabled
				v["connectorRef"] = row.ConnectorRef
				installationViews = append(installationViews, v)
			}
		}
		items = append(items, map[string]any{
			"id": x.Ref, "ref": x.Ref, "name": x.Name, "description": x.Description,
			"package": map[string]any{"slug": x.Package.Slug, "name": x.Package.Name, "icon": x.Package.Icon, "accent": x.Package.Accent, "homepage": x.Package.Homepage},
			"auth":    auth,
			"status":  status, "ready": ready, "enabled": ready,
			"lockedByPlatform":   false,
			"profile":            map[string]any{"key": x.Auth.Profile, "label": profileLabel, "shared": false, "connectorRefs": []string{x.Ref}, "configuredFields": fields, "enabled": profileEnabled},
			"credentialSource":   credentialSource,
			"configuredFields":   fields,
			"configuredSettings": configuredSettings,
			"authorized":         false, "installations": installationViews,
			"installedSpaces": installed[x.Ref],
			"docsUrl":         x.Auth.DocsURL, "hasTools": false, "capabilities": []any{},
			"authKind": x.AuthKind, "installedAgents": installed[x.Ref],
		})
	}
	httpx.JSON(w, 200, map[string]any{"connectors": items})
}
func (h *handler) configuredProfileFields(scopeKey, profileKey, configEnc string) []string {
	fields := []string{}
	if raw, e := decrypt(h.deps.Secret, scopeKey+":"+profileKey, configEnc); e == nil {
		var cfg map[string]any
		if json.Unmarshal(raw, &cfg) == nil {
			for k, v := range cfg {
				if v != nil && v != "" {
					fields = append(fields, k)
				}
			}
		}
	}
	return fields
}
func (h *handler) platformProfile(row models.ConnectorAuthProfile) map[string]any {
	refs := []string{}
	fields := []AuthField{}
	fieldSeen := map[string]bool{}
	docsURL := ""
	for _, x := range providers {
		if x.Auth.Profile != row.ProfileKey {
			continue
		}
		refs = append(refs, x.Ref)
		for _, f := range x.Auth.Fields {
			if fieldSeen[f.Key] {
				continue
			}
			fieldSeen[f.Key] = true
			fields = append(fields, f)
		}
		if docsURL == "" {
			docsURL = x.Auth.DocsURL
		}
	}
	item := map[string]any{
		"key": row.ProfileKey, "label": row.Label, "kind": row.Kind,
		"enabled": row.Enabled, "custom": len(refs) == 0,
		"fields": fields, "connectorRefs": refs,
		"configuredFields": h.configuredProfileFields(row.ScopeKey, row.ProfileKey, row.ConfigEnc),
	}
	if docsURL != "" {
		item["docsUrl"] = docsURL
	}
	return item
}
func (h *handler) listProfiles(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if r.URL.Query().Get("scope") == "platform" {
		if !p.IsPlatformAdmin {
			httpx.Error(w, 403, "platform admin only")
			return
		}
		var rows []models.ConnectorAuthProfile
		if e := h.deps.Gorm.WithContext(r.Context()).
			Where("scope_key = ?", "platform").
			Order("profile_key").
			Find(&rows).Error; e != nil {
			writeErr(w, e)
			return
		}
		items := make([]map[string]any, 0)
		for _, row := range rows {
			items = append(items, h.platformProfile(row))
		}
		httpx.JSON(w, 200, map[string]any{"profiles": items})
		return
	}
	var rows []models.ConnectorAuthProfile
	if e := h.deps.Gorm.WithContext(r.Context()).
		Where("scope_key IN ?", []string{p.TenantID, "platform"}).
		Order("scope_key DESC,profile_key").
		Find(&rows).Error; e != nil {
		writeErr(w, e)
		return
	}
	items := make([]map[string]any, 0)
	for _, row := range rows {
		fields := h.configuredProfileFields(row.ScopeKey, row.ProfileKey, row.ConfigEnc)
		items = append(items, map[string]any{"id": *row.ID, "profileKey": row.ProfileKey, "label": row.Label, "kind": row.Kind, "enabled": row.Enabled, "configuredFields": fields, "createdAt": row.CreatedAt, "updatedAt": row.UpdatedAt})
	}
	httpx.JSON(w, 200, map[string]any{"profiles": items})
}
func requireTenantIntegrationAdmin(w http.ResponseWriter, r *http.Request) bool {
	p := principal(r)
	if p.APIKey || p.OAuth {
		httpx.Error(w, http.StatusForbidden, "Admin only")
		return false
	}
	if !p.Can(perm.PluginsManage) {
		httpx.PermissionDenied(w, perm.PluginsManage)
		return false
	}
	return true
}

func (h *handler) putProfile(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	key := chi.URLParam(r, "profileKey")
	scope := r.URL.Query().Get("scope")
	if scope == "platform" {
		if p.APIKey || p.OAuth || !p.IsPlatformAdmin {
			httpx.Error(w, 403, "platform admin only")
			return
		}
	} else if !requireTenantIntegrationAdmin(w, r) {
		return
	}
	var b struct {
		Label, Kind string
		Enabled     *bool           `json:"enabled"`
		Config      json.RawMessage `json:"config"`
	}
	if httpx.DecodeJSON(r, &b) != nil || key == "" || b.Kind == "" {
		httpx.Error(w, 400, "kind required")
		return
	}
	enabled := true
	if b.Enabled != nil {
		enabled = *b.Enabled
	}
	if len(b.Config) == 0 {
		b.Config = json.RawMessage(`{}`)
	}
	scopeKey := p.TenantID
	if scope == "platform" {
		scopeKey = "platform"
	}
	enc, e := encrypt(h.deps.Secret, scopeKey+":"+key, b.Config)
	if e != nil {
		writeErr(w, e)
		return
	}
	now := h.now().Format(time.RFC3339Nano)
	row := models.ConnectorAuthProfile{ID: strPtr(h.id()), ScopeKey: scopeKey, ProfileKey: key, Label: b.Label, Kind: b.Kind, Enabled: enabled, ConfigEnc: enc, CreatedAt: now, UpdatedAt: now}
	e = h.deps.Gorm.WithContext(r.Context()).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "scope_key"}, {Name: "profile_key"}},
		DoUpdates: clause.AssignmentColumns([]string{"label", "kind", "enabled", "config_enc", "updated_at"}),
	}).Create(&row).Error
	if e != nil {
		writeErr(w, e)
		return
	}
	if scope == "platform" {
		httpx.JSON(w, 200, map[string]any{"profile": h.platformProfile(models.ConnectorAuthProfile{ID: row.ID, ScopeKey: scopeKey, ProfileKey: key, Label: b.Label, Kind: b.Kind, Enabled: enabled, ConfigEnc: enc, CreatedAt: now, UpdatedAt: now})})
		return
	}
	httpx.JSON(w, 200, map[string]any{"profile": map[string]any{"profileKey": key, "label": b.Label, "kind": b.Kind, "enabled": enabled}})
}
func (h *handler) deleteProfile(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	scope := r.URL.Query().Get("scope")
	if scope == "platform" {
		if p.APIKey || p.OAuth || !p.IsPlatformAdmin {
			httpx.Error(w, 403, "platform admin only")
			return
		}
	} else if !requireTenantIntegrationAdmin(w, r) {
		return
	}
	scopeKey := p.TenantID
	if scope == "platform" {
		scopeKey = "platform"
	}
	res := h.deps.Gorm.WithContext(r.Context()).Where("scope_key = ? AND profile_key = ?", scopeKey, chi.URLParam(r, "profileKey")).Delete(&models.ConnectorAuthProfile{})
	if res.Error != nil {
		writeErr(w, res.Error)
		return
	}
	if res.RowsAffected == 0 {
		httpx.Error(w, 404, "Not found")
		return
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
}
func (h *handler) sharedOAuth(w http.ResponseWriter, r *http.Request) {
	var rows []models.ConnectorAuthProfile
	if e := h.deps.Gorm.WithContext(r.Context()).Where("scope_key = ? AND enabled = true", "platform").Order("profile_key").Find(&rows).Error; e != nil {
		writeErr(w, e)
		return
	}
	items := make([]map[string]any, 0)
	for _, row := range rows {
		items = append(items, map[string]any{"profileKey": row.ProfileKey, "label": row.Label, "kind": row.Kind, "enabled": row.Enabled})
	}
	httpx.JSON(w, 200, map[string]any{"profiles": items})
}

type connectorOAuthState struct {
	ID                   string `gorm:"column:id;primaryKey"`
	TenantID             string `gorm:"column:tenant_id"`
	SourceScope          string `gorm:"column:source_scope"`
	SourceProfileID      string `gorm:"column:source_profile_id"`
	DestinationScope     string `gorm:"column:destination_scope"`
	DestinationProfileID string `gorm:"column:destination_profile_id"`
	ExpiresAt            int64  `gorm:"column:expires_at"`
	CreatedAt            string `gorm:"column:created_at"`
}

func (connectorOAuthState) TableName() string { return "connector_oauth_states" }

const connectorOAuthNonceCookie = "zakura_connector_oauth_nonce"

type connectorOAuthStatePayload struct {
	StateID              string `json:"stateId"`
	TenantID             string `json:"tenantId"`
	UserID               string `json:"userId"`
	AgentID              string `json:"agentId"`
	SpaceID              string `json:"spaceId"`
	Ref                  string `json:"ref"`
	ProfileKey           string `json:"profileKey"`
	SourceScope          string `json:"sourceScope"`
	SourceProfileID      string `json:"sourceProfileId"`
	DestinationScope     string `json:"destinationScope"`
	DestinationProfileID string `json:"destinationProfileId"`
	RedirectURI          string `json:"redirectUri"`
	NonceHash            string `json:"nonceHash,omitempty"`
	Exp                  int64  `json:"exp"`
}

func connectorOAuthOrigin(raw string) (string, string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !u.IsAbs() || u.Opaque != "" || u.User != nil || u.Host == "" {
		return "", "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", "", false
	}
	return scheme, strings.ToLower(u.Host), true
}

func validateConnectorRedirectURI(raw, webURL, publicURL string) error {
	scheme, host, ok := connectorOAuthOrigin(raw)
	if !ok {
		return errors.New("invalid redirectURI")
	}
	for _, allowed := range []string{webURL, publicURL} {
		if strings.TrimSpace(allowed) == "" {
			continue
		}
		aScheme, aHost, aOK := connectorOAuthOrigin(allowed)
		if aOK && scheme == aScheme && host == aHost {
			return nil
		}
	}
	return errors.New("redirectURI origin is not allowed")
}

func validateConnectorAuthURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !u.IsAbs() || u.Opaque != "" || u.User != nil || u.Host == "" || u.Hostname() == "" {
		return nil, errors.New("invalid authorizationUrl")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme == "https" {
		return u, nil
	}
	if scheme == "http" {
		host := strings.TrimSuffix(strings.ToLower(strings.Trim(u.Hostname(), "[]")), ".")
		if host == "localhost" {
			return u, nil
		}
		if addr, parseErr := netip.ParseAddr(host); parseErr == nil && addr.Unmap().IsLoopback() {
			return u, nil
		}
	}
	return nil, errors.New("authorizationUrl must use https")
}

func connectorOAuthNonceHash(nonce string) string {
	sum := sha256.Sum256([]byte(nonce))
	return hex.EncodeToString(sum[:])
}

func (h *handler) profileConfigRow(ctx context.Context, tenant, key string) (models.ConnectorAuthProfile, map[string]any, error) {
	var row models.ConnectorAuthProfile
	e := h.deps.Gorm.WithContext(ctx).
		Where("scope_key IN ? AND profile_key = ? AND enabled = true", []string{tenant, "platform"}, key).
		Order(clause.OrderBy{Expression: clause.Expr{SQL: "CASE WHEN scope_key = ? THEN 0 ELSE 1 END", Vars: []any{tenant}}}).
		First(&row).Error
	if e != nil {
		return row, nil, e
	}
	raw, e := decrypt(h.deps.Secret, row.ScopeKey+":"+key, row.ConfigEnc)
	if e != nil {
		return row, nil, e
	}
	var cfg map[string]any
	e = json.Unmarshal(raw, &cfg)
	return row, cfg, e
}

func (h *handler) profileConfig(ctx context.Context, tenant, key string) (map[string]any, error) {
	_, cfg, e := h.profileConfigRow(ctx, tenant, key)
	return cfg, e
}
func (h *handler) oauthStart(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	ref := chi.URLParam(r, "ref")
	if !validRef(ref) {
		httpx.Error(w, 404, "Unknown connector")
		return
	}
	var b struct{ ProfileKey, AgentID, SpaceID, RedirectURI string }
	if httpx.DecodeJSON(r, &b) != nil || b.ProfileKey == "" {
		httpx.Error(w, 400, "profileKey required")
		return
	}
	if e := validateConnectorRedirectURI(b.RedirectURI, h.deps.WebURL, h.deps.PublicURL); e != nil {
		httpx.Error(w, 400, e.Error())
		return
	}
	if b.SpaceID != "" || b.AgentID != "" {
		space, e := h.resourceSpace(r, b.SpaceID, b.AgentID)
		if e != nil {
			writeErr(w, e)
			return
		}
		b.SpaceID = space
	}
	row, cfg, e := h.profileConfigRow(r.Context(), p.TenantID, b.ProfileKey)
	if e != nil {
		writeErr(w, e)
		return
	}
	authURL, _ := cfg["authorizationUrl"].(string)
	clientID, _ := cfg["clientId"].(string)
	if authURL == "" || clientID == "" {
		httpx.Error(w, 400, "OAuth profile is incomplete")
		return
	}
	u, e := validateConnectorAuthURL(authURL)
	if e != nil {
		writeErr(w, e)
		return
	}
	if row.ID == nil || *row.ID == "" {
		httpx.Error(w, 400, "profile unavailable")
		return
	}
	nonceBytes := make([]byte, 32)
	if _, e = rand.Read(nonceBytes); e != nil {
		httpx.Error(w, 500, "failed to initialize OAuth session")
		return
	}
	nonce := base64.RawURLEncoding.EncodeToString(nonceBytes)
	now := h.now()
	destinationProfileID := *row.ID
	if row.ScopeKey == "platform" {
		destinationProfileID = h.id()
	}
	sp := connectorOAuthStatePayload{
		StateID: h.id(), TenantID: p.TenantID, UserID: p.UserID, AgentID: b.AgentID, SpaceID: b.SpaceID,
		Ref: ref, ProfileKey: b.ProfileKey, SourceScope: row.ScopeKey, SourceProfileID: *row.ID,
		DestinationScope: p.TenantID, DestinationProfileID: destinationProfileID, RedirectURI: b.RedirectURI,
		NonceHash: connectorOAuthNonceHash(nonce),
		Exp:       now.Add(10 * time.Minute).Unix(),
	}
	_ = h.deps.Gorm.WithContext(r.Context()).Where("tenant_id = ? AND expires_at < ?", p.TenantID, now.Unix()).Delete(&connectorOAuthState{}).Error
	issued := connectorOAuthState{
		ID: sp.StateID, TenantID: sp.TenantID, SourceScope: sp.SourceScope, SourceProfileID: sp.SourceProfileID,
		DestinationScope: sp.DestinationScope, DestinationProfileID: sp.DestinationProfileID,
		ExpiresAt: sp.Exp, CreatedAt: now.Format(time.RFC3339Nano),
	}
	if e = h.deps.Gorm.WithContext(r.Context()).Create(&issued).Error; e != nil {
		writeErr(w, e)
		return
	}
	statePayload, _ := json.Marshal(sp)
	sig := hmac.New(sha256.New, h.deps.Secret)
	sig.Write(statePayload)
	state := base64.RawURLEncoding.EncodeToString(statePayload) + "." + base64.RawURLEncoding.EncodeToString(sig.Sum(nil))
	q := u.Query()
	q.Set("client_id", clientID)
	q.Set("response_type", "code")
	q.Set("state", state)
	q.Set("redirect_uri", b.RedirectURI)
	if scopes, ok := cfg["scopes"].([]any); ok {
		vals := make([]string, 0, len(scopes))
		for _, v := range scopes {
			if x, ok := v.(string); ok {
				vals = append(vals, x)
			}
		}
		q.Set("scope", strings.Join(vals, " "))
	}
	u.RawQuery = q.Encode()
	http.SetCookie(w, &http.Cookie{
		Name:     connectorOAuthNonceCookie,
		Value:    nonce,
		Path:     "/api/connectors/oauth/complete",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   strings.HasPrefix(strings.ToLower(strings.TrimSpace(h.deps.PublicURL)), "https://"),
		MaxAge:   600,
	})
	httpx.JSON(w, 200, map[string]any{"authorizeUrl": u.String(), "state": state, "expiresAt": time.Unix(sp.Exp, 0).UTC()})
}
func (h *handler) oauthComplete(w http.ResponseWriter, r *http.Request) {
	var b struct{ Code, State string }
	if httpx.DecodeJSON(r, &b) != nil || b.Code == "" || b.State == "" {
		httpx.Error(w, 400, "code and state required")
		return
	}
	parts := strings.Split(b.State, ".")
	if len(parts) != 2 {
		httpx.Error(w, 400, "invalid state")
		return
	}
	payload, e := base64.RawURLEncoding.DecodeString(parts[0])
	if e != nil {
		httpx.Error(w, 400, "invalid state")
		return
	}
	sig, e := base64.RawURLEncoding.DecodeString(parts[1])
	if e != nil {
		httpx.Error(w, 400, "invalid state")
		return
	}
	mac := hmac.New(sha256.New, h.deps.Secret)
	mac.Write(payload)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		httpx.Error(w, 400, "invalid state")
		return
	}
	var sp connectorOAuthStatePayload
	if e = json.Unmarshal(payload, &sp); e != nil {
		httpx.Error(w, 400, "invalid state")
		return
	}
	if sp.StateID == "" || sp.TenantID == "" || sp.ProfileKey == "" || sp.SourceProfileID == "" || sp.DestinationProfileID == "" || sp.DestinationScope != sp.TenantID || (sp.SourceScope != sp.TenantID && sp.SourceScope != "platform") || (sp.SourceScope == sp.TenantID && sp.SourceProfileID != sp.DestinationProfileID) || (sp.SourceScope == "platform" && sp.SourceProfileID == sp.DestinationProfileID) {
		httpx.Error(w, 400, "invalid state")
		return
	}
	if sp.Exp < h.now().Unix() {
		httpx.Error(w, 400, "state expired")
		return
	}
	if sp.NonceHash != "" {
		cookie, cErr := r.Cookie(connectorOAuthNonceCookie)
		if cErr != nil || cookie == nil || strings.TrimSpace(cookie.Value) == "" || !hmac.Equal([]byte(connectorOAuthNonceHash(cookie.Value)), []byte(sp.NonceHash)) {
			httpx.Error(w, 400, "invalid OAuth session binding")
			return
		}
	}
	consumed := h.deps.Gorm.WithContext(r.Context()).
		Where("id = ? AND tenant_id = ? AND source_scope = ? AND source_profile_id = ? AND destination_scope = ? AND destination_profile_id = ? AND expires_at = ?", sp.StateID, sp.TenantID, sp.SourceScope, sp.SourceProfileID, sp.DestinationScope, sp.DestinationProfileID, sp.Exp).
		Delete(&connectorOAuthState{})
	if consumed.Error != nil || consumed.RowsAffected != 1 {
		httpx.Error(w, 400, "invalid or already used state")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     connectorOAuthNonceCookie,
		Value:    "",
		Path:     "/api/connectors/oauth/complete",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   strings.HasPrefix(strings.ToLower(strings.TrimSpace(h.deps.PublicURL)), "https://"),
		MaxAge:   -1,
	})
	var row models.ConnectorAuthProfile
	e = h.deps.Gorm.WithContext(r.Context()).
		Where("id = ? AND scope_key = ? AND profile_key = ? AND enabled = true", sp.SourceProfileID, sp.SourceScope, sp.ProfileKey).
		First(&row).Error
	if e != nil {
		httpx.Error(w, 400, "profile unavailable")
		return
	}
	rawConfig, e := decrypt(h.deps.Secret, row.ScopeKey+":"+row.ProfileKey, row.ConfigEnc)
	if e != nil {
		httpx.Error(w, 400, "profile unavailable")
		return
	}
	var cfg map[string]any
	if e = json.Unmarshal(rawConfig, &cfg); e != nil {
		httpx.Error(w, 400, "profile unavailable")
		return
	}
	tokenURL, _ := cfg["tokenUrl"].(string)
	clientID, _ := cfg["clientId"].(string)
	clientSecret, _ := cfg["clientSecret"].(string)
	if tokenURL == "" || clientID == "" || clientSecret == "" {
		httpx.Error(w, 400, "OAuth profile is incomplete")
		return
	}
	tokenURL, e = connectorURL(tokenURL)
	if e != nil {
		httpx.Error(w, 400, "token exchange failed")
		return
	}
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", b.Code)
	form.Set("redirect_uri", sp.RedirectURI)
	form.Set("client_id", clientID)
	form.Set("client_secret", clientSecret)
	req, e := http.NewRequestWithContext(r.Context(), http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if e != nil {
		httpx.Error(w, 400, "token exchange failed")
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, e := h.client.Do(req)
	if e != nil {
		httpx.Error(w, 400, "token exchange failed")
		return
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var tr map[string]any
	_ = json.Unmarshal(raw, &tr)
	accessToken, _ := tr["access_token"].(string)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || accessToken == "" {
		msg := "token exchange failed"
		if desc, _ := tr["error_description"].(string); desc != "" {
			if len(desc) > 200 {
				desc = desc[:200]
			}
			msg = msg + ": " + desc
		}
		httpx.Error(w, 400, msg)
		return
	}
	if row.ScopeKey == "platform" {
		delete(cfg, "accessToken")
		delete(cfg, "refreshToken")
		delete(cfg, "clientSecret")
	}
	cfg["accessToken"] = accessToken
	if refreshToken, _ := tr["refresh_token"].(string); refreshToken != "" {
		cfg["refreshToken"] = refreshToken
	}
	merged, _ := json.Marshal(cfg)
	enc, e := encrypt(h.deps.Secret, sp.DestinationScope+":"+row.ProfileKey, merged)
	if e != nil {
		writeErr(w, e)
		return
	}
	now := h.now().Format(time.RFC3339Nano)
	if row.ScopeKey == sp.DestinationScope {
		updated := h.deps.Gorm.WithContext(r.Context()).Model(&models.ConnectorAuthProfile{}).
			Where("id = ? AND scope_key = ? AND profile_key = ?", sp.DestinationProfileID, sp.DestinationScope, sp.ProfileKey).
			Updates(map[string]any{"config_enc": enc, "updated_at": now})
		if updated.Error != nil || updated.RowsAffected != 1 {
			httpx.Error(w, 400, "profile unavailable")
			return
		}
	} else {
		destination := models.ConnectorAuthProfile{
			ID: &sp.DestinationProfileID, ScopeKey: sp.DestinationScope, ProfileKey: sp.ProfileKey,
			Label: row.Label, Kind: row.Kind, Enabled: row.Enabled, ConfigEnc: enc, CreatedAt: now, UpdatedAt: now,
		}
		if e = h.deps.Gorm.WithContext(r.Context()).Create(&destination).Error; e != nil {
			httpx.Error(w, 400, "profile unavailable")
			return
		}
	}
	httpx.JSON(w, 200, map[string]any{"ok": true, "ref": sp.Ref, "profileKey": sp.ProfileKey, "agentId": sp.AgentID, "spaceId": sp.SpaceID})
}
func (h *handler) install(w http.ResponseWriter, r *http.Request) {
	ref := chi.URLParam(r, "ref")
	if !validRef(ref) {
		httpx.Error(w, 404, "Unknown connector")
		return
	}
	var b struct {
		SpaceID    string         `json:"spaceId"`
		AgentID    string         `json:"agentId"`
		ProfileKey string         `json:"profileKey"`
		Config     map[string]any `json:"config"`
		Enabled    *bool          `json:"enabled"`
	}
	if httpx.DecodeJSON(r, &b) != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	space, e := h.resourceSpace(r, b.SpaceID, b.AgentID)
	if e != nil {
		writeErr(w, e)
		return
	}
	if e = h.migrateSpaceConnectors(r.Context(), principal(r).TenantID, space); e != nil {
		writeErr(w, e)
		return
	}
	enabled := true
	if b.Enabled != nil {
		enabled = *b.Enabled
	}
	row, e := h.saveSpaceConnector(r.Context(), principal(r).TenantID, space, ref, connectorEnvelope{ProfileKey: b.ProfileKey, Config: b.Config}, enabled)
	if e != nil {
		writeErr(w, e)
		return
	}
	httpx.JSON(w, 201, map[string]any{"installation": connectionView(row)})
}
func (h *handler) uninstall(w http.ResponseWriter, r *http.Request) {
	space, e := h.resourceSpace(r, "", chi.URLParam(r, "agentId"))
	if e != nil {
		writeErr(w, e)
		return
	}
	if e = h.migrateSpaceConnectors(r.Context(), principal(r).TenantID, space); e != nil {
		writeErr(w, e)
		return
	}
	res := h.deps.Gorm.WithContext(r.Context()).Where("tenant_id = ? AND space_id = ? AND connector_ref = ?", principal(r).TenantID, space, canonicalRef(chi.URLParam(r, "ref"))).Delete(&spaceConnectorInstallation{})
	if res.Error != nil {
		writeErr(w, res.Error)
		return
	}
	if res.RowsAffected == 0 {
		httpx.Error(w, 404, "Not found")
		return
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
}
func (h *handler) listAgentConnectors(w http.ResponseWriter, r *http.Request) {
	space, e := h.resourceSpace(r, "", chi.URLParam(r, "id"))
	if e != nil {
		writeErr(w, e)
		return
	}
	if e = h.migrateSpaceConnectors(r.Context(), principal(r).TenantID, space); e != nil {
		writeErr(w, e)
		return
	}
	var rows []spaceConnectorInstallation
	if e = h.deps.Gorm.WithContext(r.Context()).Where("tenant_id = ? AND space_id = ?", principal(r).TenantID, space).Order("connector_ref").Find(&rows).Error; e != nil {
		writeErr(w, e)
		return
	}
	out := []map[string]any{}
	for _, row := range rows {
		v := connectionView(row)
		v["ref"] = row.ConnectorRef
		v["enabled"] = row.Enabled
		out = append(out, v)
	}
	httpx.JSON(w, 200, map[string]any{"connectors": out})
}
func (h *handler) updateCredentials(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Config map[string]any `json:"config"`
	}
	if httpx.DecodeJSON(r, &b) != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	row, e := h.loadConnection(r, chi.URLParam(r, "id"))
	if e != nil {
		writeErr(w, e)
		return
	}
	cfg, e := h.spaceEnvelope(row)
	if e != nil {
		writeErr(w, e)
		return
	}
	cfg.Config = b.Config
	if _, e = h.saveSpaceConnector(r.Context(), row.TenantID, row.SpaceID, row.ConnectorRef, cfg, row.Enabled); e != nil {
		writeErr(w, e)
		return
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
}
func (h *handler) putSettings(w http.ResponseWriter, r *http.Request) {
	ref := canonicalRef(chi.URLParam(r, "ref"))
	if !validRef(ref) {
		httpx.Error(w, 404, "Unknown connector")
		return
	}
	space, e := h.resourceSpace(r, r.URL.Query().Get("spaceId"), r.URL.Query().Get("agentId"))
	if e != nil {
		writeErr(w, e)
		return
	}
	var settings map[string]any
	if httpx.DecodeJSON(r, &settings) != nil || settings == nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	if e = h.migrateSpaceConnectors(r.Context(), principal(r).TenantID, space); e != nil {
		writeErr(w, e)
		return
	}
	var row spaceConnectorInstallation
	if e = h.deps.Gorm.WithContext(r.Context()).Where("tenant_id = ? AND space_id = ? AND connector_ref = ?", principal(r).TenantID, space, ref).First(&row).Error; e != nil {
		writeErr(w, e)
		return
	}
	cfg, e := h.spaceEnvelope(row)
	if e != nil {
		writeErr(w, e)
		return
	}
	cfg.Settings = settings
	if _, e = h.saveSpaceConnector(r.Context(), row.TenantID, row.SpaceID, ref, cfg, row.Enabled); e != nil {
		writeErr(w, e)
		return
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
}
