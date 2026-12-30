// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
)

func (h *handler) bootstrapMCPPolicies(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if p.IsResourceBound() {
		h.listMCPPolicies(w, r)
		return
	}
	var count int64
	if e := h.deps.Gorm.WithContext(r.Context()).Model(&models.McpPolicy{}).Where("tenant_id=?", p.TenantID).Count(&count).Error; e != nil {
		statusErr(w, e)
		return
	}
	if count == 0 {
		now := h.store.now()
		e := h.deps.Gorm.WithContext(r.Context()).Table("mcp_policies").Create(map[string]any{"id": h.store.id(), "tenant_id": p.TenantID, "agent_id": nil, "name": "Default", "policy_json": `{"includeBuiltin":true,"toolAllowlist":null,"toolDenylist":[]}`, "created_at": runtimeTimeString(now), "updated_at": runtimeTimeString(now)}).Error
		if e != nil {
			statusErr(w, e)
			return
		}
	}
	var policyRows []struct {
		ID         string  `gorm:"column:id"`
		AgentID    *string `gorm:"column:agent_id"`
		Name       string  `gorm:"column:name"`
		PolicyJSON string  `gorm:"column:policy_json"`
		CreatedAt  string  `gorm:"column:created_at"`
		UpdatedAt  string  `gorm:"column:updated_at"`
	}
	if e := h.deps.Gorm.WithContext(r.Context()).Table("mcp_policies").Select("id,agent_id,name,policy_json,created_at,updated_at").Where("tenant_id=?", p.TenantID).Order("created_at DESC").Find(&policyRows).Error; e != nil {
		statusErr(w, e)
		return
	}
	policies := []map[string]any{}
	for _, row := range policyRows {
		x := map[string]any{"id": row.ID, "agentId": row.AgentID, "name": row.Name, "apiKeyId": nil, "apiKey": nil, "createdAt": row.CreatedAt, "updatedAt": row.UpdatedAt}
		var fields map[string]any
		if json.Unmarshal([]byte(row.PolicyJSON), &fields) == nil {
			for k, v := range fields {
				x[k] = v
			}
		}
		policies = append(policies, x)
	}
	var keyRows []struct {
		ID        string `gorm:"column:id"`
		Name      string `gorm:"column:name"`
		KeyPrefix string `gorm:"column:key_prefix"`
	}
	if e := h.deps.Gorm.WithContext(r.Context()).Table("api_keys").Select("id,name,key_prefix").Where("tenant_id=? AND revoked_at IS NULL", p.TenantID).Order("created_at DESC").Find(&keyRows).Error; e != nil {
		statusErr(w, e)
		return
	}
	apiKeys := []map[string]any{}
	for _, row := range keyRows {
		apiKeys = append(apiKeys, map[string]any{"id": row.ID, "name": row.Name, "keyPrefix": row.KeyPrefix})
	}
	var instanceRows []struct {
		ID           string `gorm:"column:id"`
		Name         string `gorm:"column:name"`
		ComponentRef string `gorm:"column:component_ref"`
	}
	if e := h.deps.Gorm.WithContext(r.Context()).Table("component_instances").Select("id,name,component_ref").Where("tenant_id=?", p.TenantID).Order("created_at DESC").Find(&instanceRows).Error; e != nil {
		statusErr(w, e)
		return
	}
	instances := []map[string]any{}
	for _, row := range instanceRows {
		instances = append(instances, map[string]any{"id": row.ID, "name": row.Name, "slug": row.ComponentRef})
	}
	httpx.JSON(w, 200, map[string]any{"policies": policies, "apiKeys": apiKeys, "instances": instances})
}
func parseVSCode(raw json.RawMessage) ([]map[string]any, error) {
	var root map[string]any
	if json.Unmarshal(raw, &root) != nil {
		return nil, errors.New("invalid JSON")
	}
	if config, ok := root["config"].(string); ok {
		if json.Unmarshal([]byte(config), &root) != nil {
			return nil, errors.New("invalid config JSON")
		}
	}
	serversRaw := root["servers"]
	if serversRaw == nil {
		serversRaw = root["mcpServers"]
	}
	if serversRaw == nil {
		if mcp, ok := root["mcp"].(map[string]any); ok {
			serversRaw = mcp["servers"]
		}
	}
	servers, ok := serversRaw.(map[string]any)
	if !ok {
		return nil, errors.New("servers object not found")
	}
	out := make([]map[string]any, 0, len(servers))
	for name, value := range servers {
		cfg, ok := value.(map[string]any)
		if !ok {
			continue
		}
		entry := map[string]any{"name": name, "key": name, "kind": "stdio", "importPreview": map[string]any{"providerId": "stdio-mcp", "name": name, "slug": slugify(name)}}
		if u, ok := cfg["url"].(string); ok {
			entry["url"] = u
			entry["mcpUrl"] = u
			entry["kind"] = "http"
		}
		if command, ok := cfg["command"].(string); ok {
			entry["command"] = command
		}
		entry["config"] = cfg
		out = append(out, entry)
	}
	return out, nil
}
func (h *handler) parseVSCodeMCP(w http.ResponseWriter, r *http.Request) {
	raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	if e != nil {
		httpx.Error(w, 413, "body too large")
		return
	}
	items, e := parseVSCode(raw)
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 200, map[string]any{"servers": items, "entries": items})
}
func (h *handler) importVSCodeMCP(w http.ResponseWriter, r *http.Request) {
	raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	if e != nil {
		httpx.Error(w, 413, "body too large")
		return
	}
	items, e := parseVSCode(raw)
	if e != nil {
		httpx.Error(w, 400, e.Error())
		return
	}
	var options struct {
		SpaceID      *string  `json:"spaceId"`
		SpaceIDs     []string `json:"spaceIds"`
		AgentID      *string  `json:"agentId"`
		OwnerAgentID *string  `json:"ownerAgentId"`
		AgentIDs     []string `json:"agentIds"`
		InstallScope string   `json:"installScope"`
		Keys         []string `json:"keys"`
		Start        *bool    `json:"start"`
	}
	_ = json.Unmarshal(raw, &options)
	created := []map[string]any{}
	failures := []map[string]any{}
	for _, item := range items {
		name, _ := item["name"].(string)
		if len(options.Keys) > 0 && !listContains(options.Keys, name) {
			continue
		}
		cfg, _ := json.Marshal(item["config"])
		var body stdioImportBody
		if json.Unmarshal(cfg, &body) != nil {
			failures = append(failures, map[string]any{"name": name, "error": "invalid server config"})
			continue
		}
		body.Name = name
		body.SpaceID = options.SpaceID
		body.SpaceIDs = options.SpaceIDs
		if body.AgentID == nil {
			body.AgentID = options.AgentID
		}
		if body.OwnerAgentID == nil {
			body.OwnerAgentID = options.OwnerAgentID
		}
		if len(body.AgentIDs) == 0 {
			body.AgentIDs = options.AgentIDs
		}
		if body.InstallScope == "" {
			body.InstallScope = options.InstallScope
		}
		body.Start = options.Start
		result, err := h.installMCP(r.Context(), principal(r), body)
		if err != nil {
			failures = append(failures, map[string]any{"name": name, "error": err.Error()})
			continue
		}
		created = append(created, result)
	}
	httpx.JSON(w, 201, map[string]any{"results": created, "instances": created, "count": len(created), "errors": failures, "skipped": len(items) - len(created)})
}

func (h *handler) syncMCPStore(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	type source struct {
		ID     string `gorm:"column:id"`
		URL    string `gorm:"column:source_url"`
		Format string `gorm:"column:format"`
	}
	sources := []source{}
	if e := h.deps.Gorm.WithContext(r.Context()).Table("mcp_store_sources").Select("id,source_url,format").Where("tenant_id=? AND enabled=true", p.TenantID).Find(&sources).Error; e != nil {
		statusErr(w, e)
		return
	}
	synced := 0
	failed := map[string]string{}
	for _, s := range sources {
		target, e := h.providerURL(s.URL, "")
		if e != nil {
			failed[s.ID] = e.Error()
			continue
		}
		req, e := http.NewRequestWithContext(r.Context(), http.MethodGet, target.String(), nil)
		if e != nil {
			failed[s.ID] = e.Error()
			continue
		}
		resp, e := h.egressHTTPClient().Do(req)
		if e != nil {
			failed[s.ID] = e.Error()
			continue
		}
		raw, e := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if e != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
			failed[s.ID] = fmt.Sprintf("HTTP %d", resp.StatusCode)
			continue
		}
		var manifest map[string]any
		if json.Unmarshal(raw, &manifest) != nil {
			failed[s.ID] = "invalid JSON"
			continue
		}
		servers := manifest["servers"]
		if servers == nil {
			servers = manifest["mcpServers"]
		}
		serverRaw, _ := json.Marshal(servers)
		now := h.store.now()
		e = h.deps.Gorm.WithContext(r.Context()).Model(&models.McpStoreSource{}).Where("tenant_id=? AND id=?", p.TenantID, s.ID).Updates(map[string]any{"manifest_json": string(raw), "servers_json": string(serverRaw), "fetched_at": runtimeTimeString(now), "updated_at": runtimeTimeString(now)}).Error
		if e != nil {
			failed[s.ID] = e.Error()
			continue
		}
		if object, ok := servers.(map[string]any); ok {
			for name, meta := range object {
				metaRaw, _ := json.Marshal(meta)
				_ = h.deps.Gorm.WithContext(r.Context()).Table("store_catalog_entries").Create(map[string]any{"id": h.store.id(), "tenant_id": p.TenantID, "source_id": s.ID, "kind": "mcp", "ref": name, "name": name, "description": "", "meta_json": string(metaRaw), "updated_at": runtimeTimeString(now)}).Error
			}
		}
		synced++
	}
	httpx.JSON(w, 200, map[string]any{"synced": synced, "failed": failed})
}

const mcpUpstreamOAuthNonceCookie = "zakura_mcp_oauth_nonce"

type mcpUpstreamOAuthStateRow struct {
	ID            string  `gorm:"column:id;primaryKey"`
	TenantID      string  `gorm:"column:tenant_id"`
	UserID        string  `gorm:"column:user_id"`
	InstanceID    string  `gorm:"column:instance_id"`
	MCPURL        string  `gorm:"column:mcp_url"`
	TokenEndpoint string  `gorm:"column:token_endpoint"`
	ClientID      string  `gorm:"column:client_id"`
	SecretEnc     string  `gorm:"column:secret_enc"`
	RedirectURI   string  `gorm:"column:redirect_uri"`
	CodeVerifier  string  `gorm:"column:code_verifier"`
	NonceHash     string  `gorm:"column:nonce_hash"`
	ExpiresAt     int64   `gorm:"column:expires_at"`
	ConsumedAt    *string `gorm:"column:consumed_at"`
	CreatedAt     string  `gorm:"column:created_at"`
}

func (mcpUpstreamOAuthStateRow) TableName() string { return "mcp_upstream_oauth_states" }

func generateOAuthRandomToken(size int) (string, error) {
	buf := make([]byte, size)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func oauthNonceHash(nonce string) string {
	sum := sha256.Sum256([]byte(nonce))
	return hex.EncodeToString(sum[:])
}

func (h *handler) signMCPUpstreamOAuthStateID(stateID string) string {
	mac := hmac.New(sha256.New, h.deps.Secret)
	mac.Write([]byte("mcp-upstream-oauth:"))
	mac.Write([]byte(stateID))
	return stateID + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (h *handler) verifyMCPUpstreamOAuthStateID(value string) (string, error) {
	parts := strings.Split(value, ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", errors.New("invalid state")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", errors.New("invalid state")
	}
	mac := hmac.New(sha256.New, h.deps.Secret)
	mac.Write([]byte("mcp-upstream-oauth:"))
	mac.Write([]byte(parts[0]))
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return "", errors.New("invalid state signature")
	}
	return parts[0], nil
}

func validateMCPAuthorizationEndpoint(raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	u, err := url.Parse(trimmed)
	if err != nil || !u.IsAbs() || u.Opaque != "" || u.User != nil || u.Host == "" || u.Hostname() == "" {
		return nil, errors.New("authorizationEndpoint must be a valid https URL")
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.TrimSuffix(strings.ToLower(strings.Trim(u.Hostname(), "[]")), ".")
	if scheme == "https" {
		return u, nil
	}
	if scheme == "http" {
		if host == "localhost" {
			return u, nil
		}
		if addr, parseErr := netip.ParseAddr(host); parseErr == nil && addr.Unmap().IsLoopback() {
			return u, nil
		}
	}
	return nil, errors.New("authorizationEndpoint must use https (or loopback http)")
}

type mcpOAuthStartInput struct {
	MCPURL                string `json:"mcpUrl"`
	InstanceID            string `json:"instanceId"`
	AuthorizationEndpoint string `json:"authorizationEndpoint"`
	TokenEndpoint         string `json:"tokenEndpoint"`
	ClientID              string `json:"clientId"`
	ClientSecret          string `json:"clientSecret"`
	OAuthClientID         string `json:"oauthClientId"`
	OAuthClientSecret     string `json:"oauthClientSecret"`
	Scope                 string `json:"scope"`
	NonceHash             string `json:"-"`
}

type mcpOAuthPrepared struct {
	AuthorizeURL string
	State        string
	RedirectURI  string
	ClientSource string
}

type mcpOAuthNeedsClientError struct {
	RedirectURI string
	Message     string
}

func (e mcpOAuthNeedsClientError) Error() string { return e.Message }

func generatePKCEPair() (verifier, challenge string) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		raw := sha256.Sum256([]byte(time.Now().UTC().String()))
		verifier = base64.RawURLEncoding.EncodeToString(raw[:])
	} else {
		verifier = base64.RawURLEncoding.EncodeToString(buf)
	}
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge
}

func (h *handler) fetchOAuthJSON(ctx context.Context, rawURL string, out any) bool {
	safe, err := h.providerURL(rawURL, "")
	if err != nil {
		return false
	}
	callCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(callCtx, http.MethodGet, safe.String(), nil)
	if err != nil {
		return false
	}
	req.Header.Set("Accept", "application/json")
	resp, err := h.service.gateway.providerHTTPClient().Do(req)
	if err != nil {
		return false
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	if readErr != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false
	}
	return json.Unmarshal(body, out) == nil
}

func (h *handler) prepareMCPUpstreamOAuth(ctx context.Context, p httpx.Principal, b mcpOAuthStartInput) (mcpOAuthPrepared, int, error) {
	requestedTokenEndpoint := strings.TrimSpace(b.TokenEndpoint)
	if b.ClientID == "" {
		b.ClientID = strings.TrimSpace(b.OAuthClientID)
	}
	if b.ClientSecret == "" {
		b.ClientSecret = strings.TrimSpace(b.OAuthClientSecret)
	}
	clientSource := ""
	if b.ClientID != "" {
		clientSource = "byo"
	}
	usedStoredSecret := false
	storedTokenEndpoint := ""
	instanceClientIssuer := ""
	var savedRegistrationEndpoint *string

	var storedInst *mcpInstance
	if b.InstanceID != "" {
		inst, err := h.getMCPInstance(ctx, p.TenantID, b.InstanceID)
		if err != nil {
			return mcpOAuthPrepared{}, http.StatusNotFound, err
		}
		if _, err = h.authorizeStoredMCPInstance(ctx, p, inst); err != nil {
			return mcpOAuthPrepared{}, http.StatusNotFound, err
		}
		storedInst = &inst
		var cfg struct {
			URL                   string `json:"url"`
			MCPURL                string `json:"mcpUrl"`
			OAuthClientID         string `json:"oauthClientId"`
			AuthorizationEndpoint string `json:"oauthAuthorizationEndpoint"`
			TokenEndpoint         string `json:"oauthTokenEndpoint"`
			Scopes                string `json:"oauthScopes"`
			OAuthIssuer           string `json:"oauthIssuer"`
		}
		_ = json.Unmarshal(inst.Config, &cfg)
		instanceClientIssuer = cfg.OAuthIssuer
		storedTokenEndpoint = strings.TrimSpace(cfg.TokenEndpoint)
		storedURL := strings.TrimSpace(cfg.URL)
		if storedURL == "" {
			storedURL = strings.TrimSpace(cfg.MCPURL)
		}
		if strings.TrimSpace(b.MCPURL) == "" {
			b.MCPURL = storedURL
		} else if storedURL != "" && storedURL != strings.TrimSpace(b.MCPURL) {
			return mcpOAuthPrepared{}, http.StatusBadRequest, errors.New("OAuth URL must match the stored instance")
		}
		if b.ClientID == "" && cfg.OAuthClientID != "" {
			b.ClientID = cfg.OAuthClientID
			clientSource = "instance"
		}
		if b.AuthorizationEndpoint == "" && cfg.AuthorizationEndpoint != "" {
			b.AuthorizationEndpoint = cfg.AuthorizationEndpoint
		}
		if b.TokenEndpoint == "" && cfg.TokenEndpoint != "" {
			b.TokenEndpoint = cfg.TokenEndpoint
		}
		if b.Scope == "" && cfg.Scopes != "" {
			b.Scope = cfg.Scopes
		}
		if b.ClientSecret == "" {
			var envelope struct {
				Enc string `json:"enc"`
			}
			_ = json.Unmarshal(inst.Secret, &envelope)
			if envelope.Enc != "" {
				if plain, decErr := openSecretBox(h.deps.Secret, "mcp:"+inst.ID, envelope.Enc); decErr == nil {
					var sec struct {
						ClientSecret      string `json:"clientSecret"`
						OAuthClientSecret string `json:"oauthClientSecret"`
					}
					if json.Unmarshal(plain, &sec) == nil {
						if sec.ClientSecret != "" {
							b.ClientSecret = sec.ClientSecret
							usedStoredSecret = true
						} else if sec.OAuthClientSecret != "" {
							b.ClientSecret = sec.OAuthClientSecret
							usedStoredSecret = true
						}
					}
				}
			}
		}
	}

	b.MCPURL = strings.TrimSpace(b.MCPURL)
	if b.MCPURL == "" {
		return mcpOAuthPrepared{}, http.StatusBadRequest, errors.New("mcpUrl required")
	}
	mcpURL, err := h.providerURL(b.MCPURL, "")
	if err != nil {
		return mcpOAuthPrepared{}, http.StatusBadRequest, err
	}
	redirect := strings.TrimRight(h.deps.PublicURL, "/") + "/api/mcp/upstream-oauth/callback"

	if b.ClientID == "" && p.TenantID != "" {
		var saved models.UpstreamOauthClient
		if qErr := h.deps.Gorm.WithContext(ctx).
			Where("tenant_id = ? AND (mcp_url = ? OR host = ?)", p.TenantID, b.MCPURL, mcpURL.Host).
			Order("updated_at DESC").
			Take(&saved).Error; qErr == nil && strings.TrimSpace(saved.ClientID) != "" {
			b.ClientID = strings.TrimSpace(saved.ClientID)
			clientSource = saved.Source
			savedRegistrationEndpoint = saved.RegistrationEndpoint
			if b.Scope == "" && strings.TrimSpace(saved.Scope) != "" {
				b.Scope = strings.TrimSpace(saved.Scope)
			}
			if b.ClientSecret == "" && saved.SecretEnc != nil && *saved.SecretEnc != "" && saved.ID != nil {
				if plain, decErr := openSecretBox(h.deps.Secret, "upstream-oauth:"+*saved.ID, *saved.SecretEnc); decErr == nil {
					if secretVal := strings.TrimSpace(string(plain)); secretVal != "" {
						b.ClientSecret = secretVal
						usedStoredSecret = true
					}
				}
			}
		}
	}
	if usedStoredSecret && requestedTokenEndpoint != "" && (storedTokenEndpoint == "" || requestedTokenEndpoint != storedTokenEndpoint) {
		return mcpOAuthPrepared{}, http.StatusBadRequest, errors.New("tokenEndpoint cannot be overridden when reusing stored OAuth credentials")
	}

	prm, prmErr := h.discoverMCPProtectedResource(ctx, mcpURL)
	if prmErr != nil {
		return mcpOAuthPrepared{}, http.StatusBadGateway, prmErr
	}
	var as mcpAuthorizationServer
	if b.AuthorizationEndpoint == "" || b.TokenEndpoint == "" {
		discovered, discErr := h.discoverMCPAuthorizationServer(ctx, prm.AuthorizationServers)
		if discErr != nil {
			return mcpOAuthPrepared{}, http.StatusBadGateway, discErr
		}
		as = discovered
		if b.AuthorizationEndpoint == "" {
			b.AuthorizationEndpoint = as.AuthorizationEndpoint
		}
		if b.TokenEndpoint == "" {
			b.TokenEndpoint = as.TokenEndpoint
		}
	} else if prm.FromMetadata {
		// Configured endpoints: only bind the issuer when they belong to the
		// advertised authorization server.
		if discovered, discErr := h.discoverMCPAuthorizationServer(ctx, prm.AuthorizationServers); discErr == nil && discovered.AuthorizationEndpoint == b.AuthorizationEndpoint && discovered.TokenEndpoint == b.TokenEndpoint {
			as = discovered
		}
	}
	// Client credentials are bound to the authorization server that issued
	// them; re-register instead of reusing them with a different one.
	staleClient := false
	switch clientSource {
	case "instance":
		staleClient = instanceClientIssuer != "" && as.Issuer != "" && instanceClientIssuer != as.Issuer
	case "dcr":
		staleClient = savedRegistrationEndpoint != nil && *savedRegistrationEndpoint != "" && as.RegistrationEndpoint != "" && *savedRegistrationEndpoint != as.RegistrationEndpoint
	}
	if staleClient {
		b.ClientID, clientSource = "", ""
		if usedStoredSecret {
			b.ClientSecret, usedStoredSecret = "", false
		}
	}
	b.Scope = mcpSelectScope(b.Scope, prm)
	registrationEndpoint := as.RegistrationEndpoint

	if b.ClientID == "" && as.CIMDSupported {
		if metadataURL := h.mcpClientMetadataURL(); metadataURL != "" {
			b.ClientID = metadataURL
			clientSource = "cimd"
		}
	}
	if b.ClientID == "" && registrationEndpoint != "" {
		if regURL, regErr := h.providerURL(registrationEndpoint, ""); regErr == nil {
			regBody, _ := json.Marshal(map[string]any{
				"client_name":                "Zakura MCP",
				"redirect_uris":              []string{redirect},
				"application_type":           "web",
				"grant_types":                []string{"authorization_code", "refresh_token"},
				"response_types":             []string{"code"},
				"token_endpoint_auth_method": "none",
			})
			callCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			regReq, reqErr := http.NewRequestWithContext(callCtx, http.MethodPost, regURL.String(), bytes.NewReader(regBody))
			if reqErr == nil {
				regReq.Header.Set("Content-Type", "application/json")
				regReq.Header.Set("Accept", "application/json")
				if regResp, doErr := h.egressHTTPClient().Do(regReq); doErr == nil {
					regRaw, _ := io.ReadAll(io.LimitReader(regResp.Body, 1<<20))
					_ = regResp.Body.Close()
					if regResp.StatusCode >= 200 && regResp.StatusCode < 300 {
						var dcr struct {
							ClientID     string `json:"client_id"`
							ClientSecret string `json:"client_secret"`
						}
						if json.Unmarshal(regRaw, &dcr) == nil && strings.TrimSpace(dcr.ClientID) != "" {
							b.ClientID = strings.TrimSpace(dcr.ClientID)
							if b.ClientSecret == "" {
								b.ClientSecret = strings.TrimSpace(dcr.ClientSecret)
							}
							clientSource = "dcr"
							if p.TenantID != "" {
								recID := h.store.id()
								var secEnc *string
								if b.ClientSecret != "" {
									if enc, e := secretBox(h.deps.Secret, "upstream-oauth:"+recID, []byte(b.ClientSecret)); e == nil {
										secEnc = &enc
									}
								}
								now := runtimeTimeString(h.store.now())
								var instPtr *string
								if b.InstanceID != "" {
									idCopy := b.InstanceID
									instPtr = &idCopy
								}
								regCopy := registrationEndpoint
								_ = h.deps.Gorm.WithContext(ctx).Create(&models.UpstreamOauthClient{
									ID:                   &recID,
									TenantID:             p.TenantID,
									McpURL:               b.MCPURL,
									Host:                 mcpURL.Host,
									ClientID:             b.ClientID,
									SecretEnc:            secEnc,
									ClientName:           "Zakura MCP",
									Source:               "dcr",
									RegistrationEndpoint: &regCopy,
									Scope:                b.Scope,
									InstanceID:           instPtr,
									CreatedAt:            now,
									UpdatedAt:            now,
								}).Error
							}
						}
					}
				}
			}
			cancel()
		}
	}

	if b.ClientID == "" {
		msg := "clientId required"
		if b.InstanceID != "" {
			msg = "该服务不支持自动动态注册 OAuth 客户端，请直接改用 API Key / 访问令牌，或在高级选项中填写自备 OAuth Client ID"
		}
		return mcpOAuthPrepared{}, http.StatusBadRequest, mcpOAuthNeedsClientError{
			RedirectURI: redirect,
			Message:     msg,
		}
	}

	if storedInst != nil && (clientSource == "dcr" || clientSource == "byo") {
		patchMap := map[string]any{"oauthClientId": b.ClientID}
		if as.Issuer != "" {
			patchMap["oauthIssuer"] = as.Issuer
		}
		if b.ClientSecret != "" {
			patchMap["clientSecret"] = b.ClientSecret
		}
		if patchRaw, mErr := json.Marshal(patchMap); mErr == nil {
			if nextCfg, nextSec, pErr := h.patchMCPConfig(ctx, p.TenantID, storedInst.ID, patchRaw, p); pErr == nil {
				_ = h.deps.Gorm.WithContext(ctx).Model(&models.ComponentInstance{}).
					Where("tenant_id = ? AND id = ?", p.TenantID, storedInst.ID).
					Updates(map[string]any{"config_json": nextCfg, "secret_json": nextSec, "updated_at": runtimeTimeString(h.store.now())}).Error
			}
		}
	}

	auth, err := validateMCPAuthorizationEndpoint(b.AuthorizationEndpoint)
	if err != nil {
		return mcpOAuthPrepared{}, http.StatusBadRequest, err
	}
	safeTokenURL, err := h.providerURL(strings.TrimSpace(b.TokenEndpoint), "")
	if err != nil {
		return mcpOAuthPrepared{}, http.StatusBadRequest, err
	}

	verifier, challenge := generatePKCEPair()
	stateID, err := generateOAuthRandomToken(32)
	if err != nil {
		return mcpOAuthPrepared{}, http.StatusInternalServerError, errors.New("failed to generate OAuth state")
	}
	stateSecret, _ := json.Marshal(mcpOAuthStateSecret{Version: 2, ClientSecret: b.ClientSecret, Issuer: as.Issuer, IssRequired: as.IssParameterSupported, Resource: prm.Resource})
	secretEnc, encErr := secretBox(h.deps.Secret, "mcp-oauth-state:"+stateID, stateSecret)
	if encErr != nil {
		return mcpOAuthPrepared{}, http.StatusInternalServerError, encErr
	}
	now := h.store.now()
	expiresAt := now.Add(10 * time.Minute).Unix()
	_ = h.deps.Gorm.WithContext(ctx).Where("expires_at < ?", now.Unix()).Delete(&mcpUpstreamOAuthStateRow{}).Error
	stateRow := mcpUpstreamOAuthStateRow{
		ID:            stateID,
		TenantID:      p.TenantID,
		UserID:        p.UserID,
		InstanceID:    b.InstanceID,
		MCPURL:        b.MCPURL,
		TokenEndpoint: safeTokenURL.String(),
		ClientID:      b.ClientID,
		SecretEnc:     secretEnc,
		RedirectURI:   redirect,
		CodeVerifier:  verifier,
		NonceHash:     b.NonceHash,
		ExpiresAt:     expiresAt,
		CreatedAt:     runtimeTimeString(now),
	}
	if err := h.deps.Gorm.WithContext(ctx).Create(&stateRow).Error; err != nil {
		return mcpOAuthPrepared{}, http.StatusInternalServerError, err
	}
	state := h.signMCPUpstreamOAuthStateID(stateID)
	q := auth.Query()
	q.Set("response_type", "code")
	q.Set("client_id", b.ClientID)
	q.Set("redirect_uri", redirect)
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	q.Set("resource", prm.Resource)
	if b.Scope != "" {
		q.Set("scope", b.Scope)
	}
	auth.RawQuery = q.Encode()
	return mcpOAuthPrepared{
		AuthorizeURL: auth.String(),
		State:        state,
		RedirectURI:  redirect,
		ClientSource: clientSource,
	}, http.StatusOK, nil
}

func (h *handler) mcpOAuthStart(w http.ResponseWriter, r *http.Request) {
	var b mcpOAuthStartInput
	if httpx.DecodeJSON(r, &b) != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	nonce, err := generateOAuthRandomToken(32)
	if err != nil {
		httpx.Error(w, 500, "failed to initialize OAuth session")
		return
	}
	b.NonceHash = oauthNonceHash(nonce)
	prepared, code, err := h.prepareMCPUpstreamOAuth(r.Context(), principal(r), b)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			statusErr(w, err)
			return
		}
		httpx.Error(w, code, err.Error())
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     mcpUpstreamOAuthNonceCookie,
		Value:    nonce,
		Path:     "/api/mcp/upstream-oauth/callback",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   strings.HasPrefix(strings.ToLower(strings.TrimSpace(h.deps.PublicURL)), "https://"),
		MaxAge:   600,
	})
	httpx.JSON(w, 200, map[string]any{
		"ok":           true,
		"authorizeUrl": prepared.AuthorizeURL,
		"state":        prepared.State,
		"redirectUri":  prepared.RedirectURI,
		"clientSource": prepared.ClientSource,
	})
}

func (h *handler) redirectMCPOAuthResult(w http.ResponseWriter, r *http.Request, ok bool, instanceID, errMsg string) {
	q := url.Values{}
	if ok {
		q.Set("ok", "1")
	} else {
		q.Set("ok", "0")
		if errMsg != "" {
			q.Set("error", errMsg)
		}
	}
	if instanceID != "" {
		q.Set("instanceId", instanceID)
	}
	target := "/console/oauth/mcp-upstream/callback?" + q.Encode()
	if webBase := strings.TrimRight(strings.TrimSpace(h.deps.WebURL), "/"); webBase != "" {
		target = webBase + target
	}
	http.Redirect(w, r, target, http.StatusFound)
}

func (h *handler) mcpOAuthCallback(w http.ResponseWriter, r *http.Request) {
	stateID, e := h.verifyMCPUpstreamOAuthStateID(r.URL.Query().Get("state"))
	if e != nil {
		httpx.Error(w, 400, e.Error())
		return
	}
	var state mcpUpstreamOAuthStateRow
	if err := h.deps.Gorm.WithContext(r.Context()).Where("id = ?", stateID).Take(&state).Error; err != nil {
		httpx.Error(w, 400, "invalid or already used state")
		return
	}
	now := h.store.now()
	if state.ConsumedAt != nil {
		httpx.Error(w, 400, "invalid or already used state")
		return
	}
	if state.ExpiresAt < now.Unix() {
		httpx.Error(w, 400, "expired state")
		return
	}
	if state.NonceHash != "" {
		cookie, cErr := r.Cookie(mcpUpstreamOAuthNonceCookie)
		if cErr != nil || cookie == nil || strings.TrimSpace(cookie.Value) == "" || !hmac.Equal([]byte(oauthNonceHash(cookie.Value)), []byte(state.NonceHash)) {
			httpx.Error(w, 400, "invalid OAuth session binding")
			return
		}
	}
	consumed := h.deps.Gorm.WithContext(r.Context()).Exec(
		`UPDATE mcp_upstream_oauth_states SET consumed_at = ? WHERE id = ? AND consumed_at IS NULL AND expires_at >= ?`,
		runtimeTimeString(now), stateID, now.Unix(),
	)
	if consumed.Error != nil || consumed.RowsAffected != 1 {
		httpx.Error(w, 400, "invalid or already used state")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     mcpUpstreamOAuthNonceCookie,
		Value:    "",
		Path:     "/api/mcp/upstream-oauth/callback",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   strings.HasPrefix(strings.ToLower(strings.TrimSpace(h.deps.PublicURL)), "https://"),
		MaxAge:   -1,
	})
	flow := mcpOAuthStateSecret{}
	if state.SecretEnc != "" {
		plain, decErr := openSecretBox(h.deps.Secret, "mcp-oauth-state:"+stateID, state.SecretEnc)
		if decErr != nil {
			h.redirectMCPOAuthResult(w, r, false, state.InstanceID, "failed to decrypt OAuth client credentials")
			return
		}
		flow = decodeMCPOAuthStateSecret(plain)
	}
	// RFC 9207: check iss before acting on the response, including its error
	// fields, which must not be shown when the issuer does not match.
	if issErr := mcpValidateAuthorizationIssuer(r.URL.Query(), flow); issErr != nil {
		h.redirectMCPOAuthResult(w, r, false, state.InstanceID, issErr.Error())
		return
	}
	if upstreamErr := strings.TrimSpace(r.URL.Query().Get("error")); upstreamErr != "" {
		desc := strings.TrimSpace(r.URL.Query().Get("error_description"))
		msg := upstreamErr
		if desc != "" {
			msg = upstreamErr + ": " + desc
		}
		h.redirectMCPOAuthResult(w, r, false, state.InstanceID, msg)
		return
	}
	code := r.URL.Query().Get("code")
	if code == "" {
		httpx.Error(w, 400, "code required")
		return
	}
	safeTokenURL, e := h.providerURL(state.TokenEndpoint, "")
	if e != nil {
		h.redirectMCPOAuthResult(w, r, false, state.InstanceID, e.Error())
		return
	}
	clientSecret := flow.ClientSecret
	form := url.Values{
		"grant_type":   []string{"authorization_code"},
		"code":         []string{code},
		"redirect_uri": []string{state.RedirectURI},
		"client_id":    []string{state.ClientID},
	}
	if state.CodeVerifier != "" {
		form.Set("code_verifier", state.CodeVerifier)
	}
	if flow.Resource != "" {
		form.Set("resource", flow.Resource)
	}
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}
	req, e := http.NewRequestWithContext(r.Context(), http.MethodPost, safeTokenURL.String(), strings.NewReader(form.Encode()))
	if e != nil {
		h.redirectMCPOAuthResult(w, r, false, state.InstanceID, "invalid token endpoint")
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, e := h.egressHTTPClient().Do(req)
	if e != nil {
		h.redirectMCPOAuthResult(w, r, false, state.InstanceID, e.Error())
		return
	}
	limit := int64(2 << 20)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		limit = maxMCPErrorBytes
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, limit))
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		h.redirectMCPOAuthResult(w, r, false, state.InstanceID, boundedMCPErrorDetail(raw))
		return
	}
	var token map[string]any
	if json.Unmarshal(raw, &token) != nil {
		h.redirectMCPOAuthResult(w, r, false, state.InstanceID, "invalid token response")
		return
	}
	if state.InstanceID != "" {
		merged := map[string]any{}
		if inst, instErr := h.getMCPInstance(r.Context(), state.TenantID, state.InstanceID); instErr == nil {
			var env struct {
				Enc string `json:"enc"`
			}
			_ = json.Unmarshal(inst.Secret, &env)
			if env.Enc != "" {
				if plain, decErr := openSecretBox(h.deps.Secret, "mcp:"+state.InstanceID, env.Enc); decErr == nil {
					_ = json.Unmarshal(plain, &merged)
				}
			}
		}
		for k, v := range token {
			merged[k] = v
		}
		if at, ok := token["access_token"].(string); ok && strings.TrimSpace(at) != "" {
			merged["token"] = strings.TrimSpace(at)
		}
		// What refreshing needs later: the issuing token endpoint, client,
		// RFC 8707 resource, and the absolute expiry.
		merged["oauthTokenEndpoint"], merged["oauthClientId"] = safeTokenURL.String(), state.ClientID
		if flow.Resource != "" {
			merged["oauthResource"] = flow.Resource
		}
		if clientSecret != "" {
			merged["oauthClientSecret"] = clientSecret
		}
		delete(merged, "expires_at")
		if seconds, ok := token["expires_in"].(float64); ok && seconds > 0 {
			merged["expires_at"] = time.Now().Unix() + int64(seconds)
		}
		merged["oauthRefreshedAt"] = time.Now().UnixMilli()
		mergedRaw, _ := json.Marshal(merged)
		enc, e := secretBox(h.deps.Secret, "mcp:"+state.InstanceID, mergedRaw)
		if e != nil {
			statusErr(w, e)
			return
		}
		secret, _ := json.Marshal(map[string]any{"enc": enc, "hasToken": true})
		e = h.deps.Gorm.WithContext(r.Context()).Model(&models.ComponentInstance{}).Where("tenant_id=? AND id=?", state.TenantID, state.InstanceID).Updates(map[string]any{"secret_json": string(secret), "last_error": nil, "updated_at": runtimeTimeString(h.store.now())}).Error
		if e != nil {
			statusErr(w, e)
			return
		}
		_ = h.startMCPInstance(r.Context(), state.TenantID, state.InstanceID)
	}
	h.redirectMCPOAuthResult(w, r, true, state.InstanceID, "")
}
func (h *handler) mcpOAuthVerify(w http.ResponseWriter, r *http.Request) {
	var b struct {
		InstanceID string `json:"instanceId"`
	}
	if httpx.DecodeJSON(r, &b) != nil || b.InstanceID == "" {
		httpx.Error(w, 400, "instanceId required")
		return
	}
	inst, e := h.getMCPInstance(r.Context(), principal(r).TenantID, b.InstanceID)
	if e == nil {
		_, e = h.authorizeStoredMCPInstance(r.Context(), principal(r), inst)
	}
	if e != nil {
		statusErr(w, e)
		return
	}
	result, e := h.mcpRPC(r.Context(), inst, "tools/list", map[string]any{})
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 200, map[string]any{"ok": true, "tools": json.RawMessage(result)})
}

type exposedMCPTool struct {
	Instance  mcpInstance
	LocalName string
	Name      string
	Tool      map[string]any
}

type mcpSessionOwner struct {
	TenantID, SpaceID, AgentID, UserID, KeyID string
}

type spaceMCPSession struct {
	Watching  bool
	Elicit    bool // form-mode elicitation
	ElicitURL bool // url-mode elicitation (2025-11-25 clients)
	Pending   map[string]chan json.RawMessage
	Done      chan struct{}
	Owner     mcpSessionOwner
	Expires   time.Time
}

func (h *handler) createSpaceMCPSession(owner mcpSessionOwner, elicit bool) string {
	h.mcpMu.Lock()
	defer h.mcpMu.Unlock()
	if h.mcpSessions == nil {
		h.mcpSessions = map[string]spaceMCPSession{}
	}
	now := h.store.now()
	for id, session := range h.mcpSessions {
		if session.Expires.Before(now) {
			if s, ok := h.mcpSessions[id]; ok && s.Done != nil {
				close(s.Done)
			}
			delete(h.mcpSessions, id)
		}
	}
	id := h.store.id()
	h.mcpSessions[id] = spaceMCPSession{Elicit: elicit, Pending: make(map[string]chan json.RawMessage), Done: make(chan struct{}), Owner: owner, Expires: now.Add(30 * time.Minute)}
	return id
}

func (h *handler) validateSpaceMCPSession(id string, owner mcpSessionOwner) bool {
	if id == "" {
		return false
	}
	h.mcpMu.Lock()
	defer h.mcpMu.Unlock()
	session, ok := h.mcpSessions[id]
	if !ok || session.Owner != owner {
		return false
	}
	if session.Expires.Before(h.store.now()) {
		if s, ok := h.mcpSessions[id]; ok && s.Done != nil {
			close(s.Done)
		}
		delete(h.mcpSessions, id)
		return false
	}
	session.Expires = h.store.now().Add(30 * time.Minute)
	h.mcpSessions[id] = session
	return true
}

func (h *handler) deleteSpaceMCPSession(id string) {
	h.mcpMu.Lock()
	if s, ok := h.mcpSessions[id]; ok && s.Done != nil {
		close(s.Done)
	}
	delete(h.mcpSessions, id)
	h.mcpMu.Unlock()
}

var errMCPTokenScope = errors.New("token is bound to a different space")

func (h *handler) mcpSpaceForRequest(r *http.Request, p httpx.Principal) (string, string, bool, error) {
	if r.URL.Path == "/mcp" {
		space, _, err := h.authorizeMCPScope(r.Context(), p, "", "")
		if err != nil {
			return "", "", false, errMCPTokenScope
		}
		return space, "", false, nil
	}
	path := r.URL.Path
	alias := strings.HasPrefix(path, "/mcp/agents/")
	prefix := "/mcp/spaces/"
	if alias {
		prefix = "/mcp/agents/"
	}
	if !strings.HasPrefix(path, prefix) {
		return "", "", false, ErrNotFound
	}
	slug, err := url.PathUnescape(strings.TrimPrefix(path, prefix))
	if err != nil || slug == "" || strings.Contains(slug, "/") {
		return "", "", alias, ErrNotFound
	}
	spaceID := ""
	if alias {
		var agentRow struct {
			SpaceID string `gorm:"column:space_id"`
		}
		if e := h.deps.Gorm.WithContext(r.Context()).Table("agents").Select("space_id").Where("tenant_id=? AND slug=?", p.TenantID, slug).Take(&agentRow).Error; e != nil {
			return "", "", alias, ErrNotFound
		}
		spaceID = agentRow.SpaceID
	} else {
		var spaceRow struct {
			ID string `gorm:"column:id"`
		}
		if e := h.deps.Gorm.WithContext(r.Context()).Table("spaces").Select("id").Where("tenant_id=? AND slug=?", p.TenantID, slug).Take(&spaceRow).Error; e != nil {
			return "", "", alias, ErrNotFound
		}
		spaceID = spaceRow.ID
	}
	space, e := h.store.GetSpace(r.Context(), p.TenantID, spaceID)
	if e != nil {
		return "", "", alias, ErrNotFound
	}
	if p.SpaceID != "" && p.SpaceID != space.ID {
		return "", "", alias, errMCPTokenScope
	}
	if p.AgentID != "" {
		var keyAgent struct {
			SpaceID string `gorm:"column:space_id"`
		}
		if e := h.deps.Gorm.WithContext(r.Context()).Table("agents").Select("space_id").Where("tenant_id=? AND id=?", p.TenantID, p.AgentID).Take(&keyAgent).Error; e != nil || keyAgent.SpaceID != space.ID {
			return "", "", alias, errMCPTokenScope
		}
	}
	if alias {
		var aliasAgent struct {
			ID string `gorm:"column:id"`
		}
		if err := h.deps.Gorm.WithContext(r.Context()).Table("agents").Select("id").Where("tenant_id=? AND slug=?", p.TenantID, slug).Take(&aliasAgent).Error; err != nil || p.AgentID != "" && p.AgentID != aliasAgent.ID {
			return "", "", alias, errMCPTokenScope
		}
	}
	// Legacy signed aid-only OAuth is narrowed by the actual Agent->Space and
	// exact alias checks above. An unbound tenant token is never a Space grant.
	if p.OAuth && p.SpaceID == "" && p.AgentID == "" {
		return "", "", alias, errMCPTokenScope
	}
	return space.ID, space.Slug, alias, nil
}

func mcpStringList(value any) []string {
	raw, ok := value.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if text, ok := item.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

func listContains(list []string, values ...string) bool {
	for _, item := range list {
		for _, value := range values {
			if item == value {
				return true
			}
		}
	}
	return false
}

func (h *handler) exposedMCPTools(r *http.Request, p httpx.Principal, agentID, spaceID string) ([]exposedMCPTool, error) {
	if agentID == "" {
		agentID = p.AgentID
	}
	spaceID, agentID, err := h.authorizeMCPScope(r.Context(), p, spaceID, agentID)
	if err != nil {
		return nil, err
	}
	scoped := mcpScopedPrincipal(p, spaceID, agentID)
	instances, err := h.accessibleMCPInstances(r, scoped, spaceID)
	if err != nil {
		return nil, err
	}
	policies, err := h.effectiveMCPPolicies(r.Context(), p.TenantID, agentID, spaceID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	definitions := make([][]map[string]any, len(instances))
	jobs := make(chan int)
	var workers sync.WaitGroup
	// Lists come from the per-instance cache; a cold or slow upstream costs at
	// most mcpToolsColdWait, in parallel with the others.
	for range min(16, len(instances)) {
		workers.Go(func() {
			for index := range jobs {
				definitions[index], _ = h.listMCPToolDefinitions(ctx, instances[index])
			}
		})
	}
dispatch:
	for i := range instances {
		select {
		case jobs <- i:
		case <-ctx.Done():
			break dispatch
		}
	}
	close(jobs)
	workers.Wait()
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	out := []exposedMCPTool{}
	for i, instance := range instances {
		listed := definitions[i]
		for _, tool := range listed {
			local, _ := tool["name"].(string)
			if local == "" || !policies.operationAllowed(instance, "tools/call", local) {
				continue
			}
			out = append(out, exposedMCPTool{Instance: instance, LocalName: local, Name: slugify(instance.Ref) + "__" + local, Tool: tool})
		}
	}
	return out, nil
}

func (h *handler) accessibleMCPInstances(r *http.Request, p httpx.Principal, spaceID string) ([]mcpInstance, error) {
	spaceID, agentID, scopeErr := h.authorizeMCPScope(r.Context(), p, spaceID, p.AgentID)
	if scopeErr != nil {
		return nil, scopeErr
	}
	policies, policyErr := h.effectiveMCPPolicies(r.Context(), p.TenantID, agentID, spaceID)
	if policyErr != nil {
		return nil, policyErr
	}
	spaceOverrides, _ := h.loadScopedPluginOverrides(r.Context(), p.TenantID, "mcp", "space", spaceID)
	var agentOverrides map[string]bool
	if agentID != "" {
		agentOverrides, _ = h.loadScopedPluginOverrides(r.Context(), p.TenantID, "mcp", "agent", agentID)
	}
	var rows []struct {
		ID string `gorm:"column:id"`
	}
	if err := h.deps.Gorm.WithContext(r.Context()).Raw(`SELECT DISTINCT i.id AS id FROM component_instances i JOIN agent_bindings b ON b.instance_id=i.id AND b.tenant_id=i.tenant_id WHERE i.tenant_id=? AND (i.agent_id IS NULL OR i.agent_id='') AND (i.owner_agent_id IS NULL OR i.owner_agent_id='') AND b.space_id=? AND b.agent_id IS NULL AND i.component_type='mcp' AND i.status IN ('ready','running') ORDER BY i.id`, p.TenantID, spaceID).Scan(&rows).Error; err != nil {
		return nil, err
	}
	type candidate struct {
		id         string
		agentOwned bool
	}
	candidates := make([]candidate, 0, len(rows))
	seen := map[string]bool{}
	for _, row := range rows {
		if row.ID != "" && !seen[row.ID] {
			seen[row.ID] = true
			candidates = append(candidates, candidate{id: row.ID, agentOwned: false})
		}
	}
	if agentID != "" {
		var agentRows []struct {
			ID string `gorm:"column:id"`
		}
		if err := h.deps.Gorm.WithContext(r.Context()).Raw(`SELECT DISTINCT id FROM component_instances WHERE tenant_id=? AND (owner_agent_id=? OR agent_id=?) AND component_type='mcp' AND status IN ('ready','running') ORDER BY id`, p.TenantID, agentID, agentID).Scan(&agentRows).Error; err != nil {
			return nil, err
		}
		for _, row := range agentRows {
			if row.ID != "" && !seen[row.ID] {
				seen[row.ID] = true
				candidates = append(candidates, candidate{id: row.ID, agentOwned: true})
			}
		}
	}
	out := make([]mcpInstance, 0, len(candidates))
	for _, cand := range candidates {
		if isMCPDisabledByOverrides(spaceOverrides, agentOverrides, cand.id, cand.agentOwned) || !policies.instanceAllowed(cand.id) {
			continue
		}
		if instance, err := h.getMCPInstance(r.Context(), p.TenantID, cand.id); err == nil {
			if _, stdio := stdioBodyFromConfig(instance.Config); stdio {
				owner, e := h.mcpOwnerSpace(r.Context(), instance)
				if e != nil || owner != spaceID {
					continue
				}
			}
			out = append(out, instance)
		}
	}
	return out, nil
}

func encodeMCPResourceURI(instanceID, upstream string) string {
	return "zakura-mcp://" + url.PathEscape(instanceID) + "/" + base64.RawURLEncoding.EncodeToString([]byte(upstream))
}

// qualifyMCPResourceTemplate keeps RFC 6570 variables visible to MCP clients
// while carrying the exact upstream template in an opaque, reversible path.
// All variables are collected into the query expansion of the qualified URI;
// resources/read expands them back into the upstream operator/explode form.
// This avoids the old behaviour of base64-encoding braces, which advertised a
// string no URI-template client could expand.
func qualifyMCPResourceTemplate(instanceID, upstream string) string {
	variables := uriTemplateVariables(upstream)
	if len(variables) == 0 {
		return encodeMCPResourceURI(instanceID, upstream)
	}
	return "zakura-mcp://" + url.PathEscape(instanceID) + "/template/" + base64.RawURLEncoding.EncodeToString([]byte(upstream)) + "{?" + strings.Join(variables, ",") + "}"
}

func uriTemplateVariables(template string) []string {
	seen := map[string]bool{}
	var out []string
	for start := 0; ; {
		i := strings.IndexByte(template[start:], '{')
		if i < 0 {
			break
		}
		i += start
		j := strings.IndexByte(template[i+1:], '}')
		if j < 0 {
			break
		}
		j += i + 1
		expr := template[i+1 : j]
		if len(expr) > 0 && strings.ContainsRune("+#./;?&", rune(expr[0])) {
			expr = expr[1:]
		}
		for _, spec := range strings.Split(expr, ",") {
			name := strings.TrimSuffix(strings.SplitN(spec, ":", 2)[0], "*")
			if name != "" && !seen[name] {
				seen[name] = true
				out = append(out, name)
			}
		}
		start = j + 1
	}
	return out
}

func rfc3986Escape(value string, allowReserved bool) string {
	const hexChars = "0123456789ABCDEF"
	var b strings.Builder
	for _, c := range []byte(value) {
		unreserved := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("-._~", rune(c))
		reserved := strings.ContainsRune(":/?#[]@!$&'()*+,;=", rune(c))
		if unreserved || allowReserved && reserved {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hexChars[c>>4])
			b.WriteByte(hexChars[c&15])
		}
	}
	return b.String()
}

func expandURITemplate(template string, values url.Values) (string, error) {
	var out strings.Builder
	for offset := 0; offset < len(template); {
		i := strings.IndexByte(template[offset:], '{')
		if i < 0 {
			out.WriteString(template[offset:])
			break
		}
		i += offset
		out.WriteString(template[offset:i])
		j := strings.IndexByte(template[i+1:], '}')
		if j < 0 {
			return "", errors.New("invalid upstream URI template")
		}
		j += i + 1
		expr := template[i+1 : j]
		op := byte(0)
		if len(expr) > 0 && strings.ContainsRune("+#./;?&", rune(expr[0])) {
			op, expr = expr[0], expr[1:]
		}
		var parts []string
		for _, rawSpec := range strings.Split(expr, ",") {
			explode := strings.HasSuffix(rawSpec, "*")
			spec := strings.TrimSuffix(rawSpec, "*")
			prefix := 0
			if colon := strings.IndexByte(spec, ':'); colon >= 0 {
				_, _ = fmt.Sscanf(spec[colon+1:], "%d", &prefix)
				spec = spec[:colon]
			}
			all, ok := values[spec]
			if !ok {
				continue
			}
			if len(all) == 0 {
				all = []string{""}
			}
			encoded := make([]string, 0, len(all))
			for _, value := range all {
				if prefix > 0 && len([]rune(value)) > prefix {
					value = string([]rune(value)[:prefix])
				}
				encoded = append(encoded, rfc3986Escape(value, op == '+' || op == '#'))
			}
			switch op {
			case ';':
				if explode {
					for _, value := range encoded {
						parts = append(parts, spec+func() string {
							if value == "" {
								return ""
							}
							return "=" + value
						}())
					}
				} else {
					parts = append(parts, spec+func() string {
						if len(encoded) == 1 && encoded[0] == "" {
							return ""
						}
						return "=" + strings.Join(encoded, ",")
					}())
				}
			case '?', '&':
				if explode {
					for _, value := range encoded {
						parts = append(parts, spec+"="+value)
					}
				} else {
					parts = append(parts, spec+"="+strings.Join(encoded, ","))
				}
			default:
				if explode {
					parts = append(parts, encoded...)
				} else {
					parts = append(parts, strings.Join(encoded, ","))
				}
			}
		}
		separator, prefixText := ",", ""
		switch op {
		case '#':
			prefixText = "#"
		case '.':
			prefixText, separator = ".", "."
		case '/':
			prefixText, separator = "/", "/"
		case ';':
			prefixText, separator = ";", ";"
		case '?':
			prefixText, separator = "?", "&"
		case '&':
			prefixText, separator = "&", "&"
		}
		if len(parts) > 0 {
			out.WriteString(prefixText)
			out.WriteString(strings.Join(parts, separator))
		}
		offset = j + 1
	}
	return out.String(), nil
}

func decodeMCPResourceURI(value string) (string, string, error) {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "zakura-mcp" || u.Host == "" {
		return "", "", errors.New("invalid Zakura resource URI")
	}
	encoded := strings.TrimPrefix(u.Path, "/")
	isTemplate := strings.HasPrefix(encoded, "template/")
	if isTemplate {
		encoded = strings.TrimPrefix(encoded, "template/")
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return "", "", errors.New("invalid Zakura resource URI")
	}
	upstream := string(raw)
	if isTemplate {
		upstream, err = expandURITemplate(upstream, u.Query())
		if err != nil {
			return "", "", err
		}
	}
	return u.Host, upstream, nil
}

func (h *handler) accessibleMCPInstance(r *http.Request, p httpx.Principal, spaceID, instanceID string) (mcpInstance, error) {
	instances, err := h.accessibleMCPInstances(r, p, spaceID)
	if err != nil {
		return mcpInstance{}, err
	}
	for _, instance := range instances {
		if instance.ID == instanceID {
			return instance, nil
		}
	}
	return mcpInstance{}, ErrNotFound
}

func (h *handler) mcpEntry(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Header.Get("Authorization") == "" {
		if key := strings.TrimSpace(r.Header.Get("X-API-Key")); key != "" {
			clone := r.Clone(r.Context())
			clone.Header = r.Header.Clone()
			clone.Header.Set("Authorization", "Bearer "+key)
			r = clone
		}
	}
	if fields := strings.Fields(r.Header.Get("Authorization")); len(fields) == 2 && strings.EqualFold(fields[0], "Bearer") && strings.HasPrefix(fields[1], "acpm_") {
		h.acpMCPGateway(w, r)
		return
	}
	// RFC 9728: the metadata URL is derived from the endpoint the client used,
	// so its `resource` matches that endpoint (per Space as well as /mcp).
	w = &mcpChallengeWriter{ResponseWriter: w, challenge: mcpBearerChallenge(h.deps.PublicURL, r.URL.EscapedPath())}
	httpx.Auth(h.deps)(http.HandlerFunc(h.mcpServer)).ServeHTTP(w, r)
}

func (h *handler) mcpServer(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if p.APIKey && !apiKeyScopeAllows(p, "mcp") {
		httpx.Error(w, http.StatusForbidden, "insufficient_scope")
		return
	}
	spaceID, _, _, spaceErr := h.mcpSpaceForRequest(r, p)
	if spaceErr != nil {
		if errors.Is(spaceErr, errMCPTokenScope) {
			httpx.JSON(w, http.StatusForbidden, map[string]any{"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": -32001, "message": spaceErr.Error()}})
			return
		}
		if errors.Is(spaceErr, ErrNotFound) {
			httpx.JSON(w, http.StatusNotFound, map[string]any{"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": -32004, "message": "Unknown space"}})
			return
		}
		statusErr(w, spaceErr)
		return
	}
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/mcp/agents/") && p.AgentID == "" {
		slug, _ := url.PathUnescape(strings.TrimPrefix(r.URL.Path, "/mcp/agents/"))
		var aliasAgent struct {
			ID string `gorm:"column:id"`
		}
		if err := h.deps.Gorm.WithContext(r.Context()).Table("agents").Select("id").Where("tenant_id=? AND slug=?", p.TenantID, slug).Take(&aliasAgent).Error; err != nil {
			statusErr(w, ErrNotFound)
			return
		}
		p.AgentID = aliasAgent.ID
	}
	p.SpaceID = spaceID
	r = r.WithContext(httpx.WithPrincipal(r.Context(), p))
	owner := mcpSessionOwner{TenantID: p.TenantID, SpaceID: spaceID, AgentID: p.AgentID, UserID: p.UserID, KeyID: p.APIKeyID}
	sessionID := strings.TrimSpace(r.Header.Get("Mcp-Session-Id"))
	if r.Method == http.MethodGet {
		if !h.validateSpaceMCPSession(sessionID, owner) {
			httpx.Error(w, http.StatusBadRequest, "Invalid or missing session ID")
			return
		}
		h.watchMCPTools(w, r, p, spaceID, sessionID, 15*time.Second)
		return
	}
	if r.Method == http.MethodDelete {
		if !h.validateSpaceMCPSession(sessionID, owner) {
			httpx.Error(w, http.StatusBadRequest, "Invalid or missing session ID")
			return
		}
		h.deleteSpaceMCPSession(sessionID)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST, GET, OPTIONS")
		httpx.Error(w, 405, "method not allowed")
		return
	}
	var req rpcEnvelope
	if httpx.DecodeJSON(r, &req) != nil {
		httpx.Error(w, 400, "invalid JSON-RPC request")
		return
	}
	if req.Method == "" {
		if !h.acceptMCPAnswer(sessionID, owner, req) {
			httpx.Error(w, 400, "invalid MCP response")
			return
		}
		w.WriteHeader(http.StatusAccepted)
		return
	}
	// Dual-era endpoint: initialize selects session-based legacy semantics; a
	// request carrying a modern protocol version is served statelessly.
	reqParams, _ := req.Params.(map[string]any)
	reqMeta, _ := reqParams["_meta"].(map[string]any)
	_, hasModernMeta := reqMeta[mcpMetaProtocolVersion]
	headerVersion := strings.TrimSpace(r.Header.Get("MCP-Protocol-Version"))
	modern := req.Method != "initialize" && (hasModernMeta || mcpIsModernVersion(headerVersion))
	if modern {
		if status, rpcErr := mcpModernRequestError(r, req.Method, reqParams); rpcErr != nil {
			httpx.JSON(w, status, map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": rpcErr})
			return
		}
		if req.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		// Sessions do not exist in this revision; server requests (elicitation)
		// are never sent on a modern response stream.
		sessionID = ""
	} else {
		if headerVersion != "" && req.Method != "initialize" && !mcpIsLegacyVersion(headerVersion) {
			httpx.JSON(w, http.StatusBadRequest, map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": mcpUnsupportedVersionError(headerVersion)})
			return
		}
		if req.Method == "initialize" {
			if sessionID != "" {
				httpx.JSON(w, http.StatusBadRequest, map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32000, "message": "initialize must not reuse a session"}})
				return
			}
			caps, _ := reqParams["capabilities"].(map[string]any)
			elicitation, hasElicitation := caps["elicitation"].(map[string]any)
			_, form := elicitation["form"]
			_, urlMode := elicitation["url"]
			// An empty elicitation capability means form mode only.
			sessionID = h.createSpaceMCPSession(owner, hasElicitation && (form || !urlMode))
			if hasElicitation && urlMode {
				h.mcpMu.Lock()
				if sess, ok := h.mcpSessions[sessionID]; ok {
					sess.ElicitURL = true
					h.mcpSessions[sessionID] = sess
				}
				h.mcpMu.Unlock()
			}
			w.Header().Set("Mcp-Session-Id", sessionID)
		} else if req.Method != "ping" && !h.validateSpaceMCPSession(sessionID, owner) {
			httpx.JSON(w, http.StatusBadRequest, map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32000, "message": "Invalid or missing session ID"}})
			return
		}
		if req.ID == nil {
			// notifications/initialized, cancelled, roots changes, and any
			// unknown notification are accepted and otherwise ignored.
			w.WriteHeader(http.StatusAccepted)
			return
		}
	}
	var relay *mcpCallRelay
	reply := func(result any, rpcErr any) {
		response := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		if rpcErr != nil {
			response["error"] = rpcErr
		} else if modern {
			response["result"] = mcpModernResult(req.Method, result)
		} else {
			response["result"] = result
		}
		if relay != nil && relay.started {
			_ = relay.emit(response)
			return
		}
		status := http.StatusOK
		if modern {
			if e, _ := rpcErr.(map[string]any); e != nil && e["code"] == -32601 {
				status = http.StatusNotFound
			}
		}
		httpx.JSON(w, status, response)
	}
	if _, acp := acpMCPCallerFrom(r.Context()); modern && !acp && mcpInputCapable(req.Method) {
		// Modern clients answer upstream input requests themselves (MRTR
		// pass-through); see mcp_passthrough.go.
		pass, err := h.mcpNewPassthrough(mcpPassthroughBinding{Tenant: p.TenantID, User: p.UserID, Key: p.APIKeyID, Agent: p.AgentID, Space: spaceID}, reqParams)
		if err != nil {
			reply(nil, map[string]any{"code": -32602, "message": err.Error()})
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), mcpPassthroughKey{}, pass))
	}
	inputReply := func(err error) bool {
		if result, ok := mcpPassthroughReply(err); ok {
			reply(result, nil)
			return true
		}
		return false
	}
	switch req.Method {
	case "initialize":
		requested, _ := reqParams["protocolVersion"].(string)
		reply(map[string]any{"protocolVersion": mcpNegotiateLegacyVersion(requested), "capabilities": mcpServerCapabilities(), "serverInfo": mcpImplementationInfo()}, nil)
	case "server/discover":
		reply(mcpDiscoverResult(), nil)
	case "subscriptions/listen":
		if !modern {
			reply(nil, map[string]any{"code": -32601, "message": "method not found"})
			return
		}
		h.listenMCPSubscriptions(w, r, p, spaceID, req.ID, reqParams, 15*time.Second)
	case "ping":
		if modern {
			reply(nil, map[string]any{"code": -32601, "message": "method not found"})
			return
		}
		reply(map[string]any{}, nil)
	case "tools/list":
		exposed, e := h.exposedMCPTools(r, p, "", spaceID)
		if e != nil {
			reply(nil, map[string]any{"code": -32603, "message": e.Error()})
			return
		}
		catalog := mcpDiscoveryCatalog(exposed)
		builtins, e := h.mcpBuiltinTools(r.Context(), p, spaceID)
		if e != nil {
			reply(nil, map[string]any{"code": -32603, "message": e.Error()})
			return
		}
		catalog.Tools = append(builtins, catalog.Tools...)
		tools := compactMCPTools(catalog)
		if r.URL.Query().Get("tools") == "expanded" {
			tools = []map[string]any{}
			for _, tool := range catalog.Tools {
				if tool.Exposure != "hidden" {
					tools = append(tools, mcpListedTool(tool))
				}
			}
		}
		reply(map[string]any{"tools": tools}, nil)
	case "tools/call":
		raw, _ := json.Marshal(req.Params)
		var pms struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if json.Unmarshal(raw, &pms) != nil || pms.Name == "" {
			reply(nil, map[string]any{"code": -32602, "message": "tool name required"})
			return
		}
		// Native calls must remain available without probing external MCP servers.
		if len(pms.Arguments) == 0 {
			pms.Arguments = json.RawMessage(`{}`)
		}
		if pms.Name == "tool_search" || pms.Name == "tool_execute" {
			definition := toolExecuteDefinition()
			if pms.Name == "tool_search" {
				definition = toolSearchDefinition()
			}
			if err := validateToolArguments(definition, pms.Arguments); err != nil {
				reply(nil, map[string]any{"code": -32602, "message": err.Error()})
				return
			}
		}
		if pms.Name == "tool_search" {
			var query toolDiscoveryQuery
			if e := json.Unmarshal(pms.Arguments, &query); e != nil {
				reply(nil, map[string]any{"code": -32602, "message": e.Error()})
				return
			}
			exposed, err := h.exposedMCPTools(r, p, "", spaceID)
			if err != nil {
				reply(nil, map[string]any{"code": -32603, "message": err.Error()})
				return
			}
			catalog := mcpDiscoveryCatalog(exposed)
			if len(query.Names) > 0 {
				builtins, err := h.mcpBuiltinTools(r.Context(), p, spaceID)
				if err != nil {
					reply(nil, map[string]any{"code": -32603, "message": err.Error()})
					return
				}
				catalog.Tools = append(catalog.Tools, builtins...)
			}
			reply(mcpStructuredResult(discoverTools(catalog.Tools, nil, query)), nil)
			return
		}
		if pms.Name == "tool_execute" {
			var call struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if json.Unmarshal(pms.Arguments, &call) != nil || call.Name == "" || call.Name == "tool_execute" || call.Name == "codemode" {
				reply(nil, map[string]any{"code": -32602, "message": "tool_execute requires a discovered tool name and arguments"})
				return
			}
			if len(call.Arguments) == 0 {
				call.Arguments = json.RawMessage(`{}`)
			}
			pms.Name, pms.Arguments = call.Name, call.Arguments
		}
		if native := strings.TrimPrefix(pms.Name, "re_"); mcpSpaceBuiltin(native) || mcpAgentBuiltin(native) {
			result, err := h.callMCPBuiltin(r, p, spaceID, native, pms.Arguments)
			if err != nil {
				reply(map[string]any{"isError": true, "content": []map[string]any{{"type": "text", "text": err.Error()}}}, nil)
				return
			}
			reply(mcpBuiltinCallResult(result), nil)
			return
		}
		exposed, e := h.exposedMCPTools(r, p, "", spaceID)
		if e != nil {
			reply(nil, map[string]any{"code": -32603, "message": e.Error()})
			return
		}
		if strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			params, _ := req.Params.(map[string]any)
			meta, _ := params["_meta"].(map[string]any)
			var token any
			switch v := meta["progressToken"].(type) {
			case string:
				token = v
			case float64:
				token = v
			}
			relay = &mcpCallRelay{h: h, session: sessionID, owner: owner, writer: w, progress: token}
			r = r.WithContext(context.WithValue(r.Context(), mcpRelayKey{}, relay))
		}
		result, e := h.callExposedMCPTool(r, p, spaceID, exposed, pms.Name, pms.Arguments)
		if e != nil {
			if inputReply(e) {
				return
			}
			reply(nil, map[string]any{"code": -32602, "message": e.Error()})
			return
		}
		reply(json.RawMessage(result), nil)
	case "resources/list", "resources/templates/list":
		instances, e := h.accessibleMCPInstances(r, p, spaceID)
		if e != nil {
			reply(nil, map[string]any{"code": -32603, "message": e.Error()})
			return
		}
		field := "resources"
		if req.Method == "resources/templates/list" {
			field = "resourceTemplates"
		}
		items := []map[string]any{}
		policies, policyErr := h.effectiveMCPPolicies(r.Context(), p.TenantID, p.AgentID, spaceID)
		if policyErr != nil {
			reply(nil, map[string]any{"code": -32603, "message": policyErr.Error()})
			return
		}
		for _, instance := range instances {
			result, err := h.mcpRPC(r.Context(), instance, req.Method, map[string]any{})
			if err != nil {
				continue
			}
			var response map[string]json.RawMessage
			_ = json.Unmarshal(result, &response)
			var listed []map[string]any
			_ = json.Unmarshal(response[field], &listed)
			for _, item := range listed {
				if uri, _ := item["uri"].(string); uri != "" {
					if !policies.operationAllowed(instance, "resources/read", uri) {
						continue
					}
					item["uri"] = encodeMCPResourceURI(instance.ID, uri)
				}
				if template, _ := item["uriTemplate"].(string); template != "" {
					if !policies.operationAllowed(instance, "resources/read", template) {
						continue
					}
					item["uriTemplate"] = qualifyMCPResourceTemplate(instance.ID, template)
				}
				mcpSetMeta(item, map[string]any{"instanceId": instance.ID, "providerId": instance.Ref})
				items = append(items, item)
			}
		}
		reply(map[string]any{field: items}, nil)
	case "resources/read":
		raw, _ := json.Marshal(req.Params)
		var params struct {
			URI string `json:"uri"`
		}
		_ = json.Unmarshal(raw, &params)
		instanceID, upstreamURI, err := decodeMCPResourceURI(params.URI)
		if err != nil {
			reply(nil, map[string]any{"code": -32602, "message": err.Error()})
			return
		}
		instance, err := h.accessibleMCPInstance(r, p, spaceID, instanceID)
		if err != nil {
			reply(nil, map[string]any{"code": -32602, "message": "Unknown resource"})
			return
		}
		result, err := h.authorizedMCPRPC(r, p, spaceID, instance, "resources/read", map[string]any{"uri": upstreamURI})
		if err != nil {
			if inputReply(err) {
				return
			}
			reply(nil, map[string]any{"code": -32000, "message": err.Error()})
			return
		}
		reply(json.RawMessage(result), nil)
	case "prompts/list":
		instances, e := h.accessibleMCPInstances(r, p, spaceID)
		if e != nil {
			reply(nil, map[string]any{"code": -32603, "message": e.Error()})
			return
		}
		items := []map[string]any{}
		policies, policyErr := h.effectiveMCPPolicies(r.Context(), p.TenantID, p.AgentID, spaceID)
		if policyErr != nil {
			reply(nil, map[string]any{"code": -32603, "message": policyErr.Error()})
			return
		}
		for _, instance := range instances {
			result, err := h.mcpRPC(r.Context(), instance, "prompts/list", map[string]any{})
			if err != nil {
				continue
			}
			var response struct {
				Prompts []map[string]any `json:"prompts"`
			}
			_ = json.Unmarshal(result, &response)
			for _, item := range response.Prompts {
				if local, _ := item["name"].(string); local != "" {
					if !policies.operationAllowed(instance, "prompts/get", local) {
						continue
					}
					item["name"] = slugify(instance.Ref) + "__" + local
					mcpSetMeta(item, map[string]any{"instanceId": instance.ID, "localName": local})
					items = append(items, item)
				}
			}
		}
		reply(map[string]any{"prompts": items}, nil)
	case "prompts/get":
		raw, _ := json.Marshal(req.Params)
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		_ = json.Unmarshal(raw, &params)
		instances, _ := h.accessibleMCPInstances(r, p, spaceID)
		for _, instance := range instances {
			prefix := slugify(instance.Ref) + "__"
			local, ok := strings.CutPrefix(params.Name, prefix)
			if !ok {
				local, ok = strings.CutPrefix(params.Name, "re_"+prefix)
			}
			if ok {
				result, err := h.authorizedMCPRPC(r, p, spaceID, instance, "prompts/get", map[string]any{"name": local, "arguments": params.Arguments})
				if err != nil {
					if inputReply(err) {
						return
					}
					reply(nil, map[string]any{"code": -32000, "message": err.Error()})
					return
				}
				reply(json.RawMessage(result), nil)
				return
			}
		}
		reply(nil, map[string]any{"code": -32602, "message": "Unknown prompt"})
	case "completion/complete":
		raw, _ := json.Marshal(req.Params)
		var params map[string]any
		_ = json.Unmarshal(raw, &params)
		ref, _ := params["ref"].(map[string]any)
		if kind, _ := ref["type"].(string); kind == "ref/resource" {
			uri, _ := ref["uri"].(string)
			id, upstream, e := decodeMCPResourceURI(uri)
			if e != nil {
				reply(nil, map[string]any{"code": -32602, "message": "Unknown completion resource"})
				return
			}
			inst, e := h.accessibleMCPInstance(r, p, spaceID, id)
			if e != nil {
				reply(nil, map[string]any{"code": -32602, "message": "Unknown completion resource"})
				return
			}
			ref["uri"] = upstream
			result, e := h.authorizedMCPRPC(r, p, spaceID, inst, "completion/complete", params)
			if e != nil {
				reply(nil, map[string]any{"code": -32000, "message": e.Error()})
				return
			}
			reply(json.RawMessage(result), nil)
			return
		}
		name, _ := ref["name"].(string)
		instances, _ := h.accessibleMCPInstances(r, p, spaceID)
		for _, instance := range instances {
			prefix := slugify(instance.Ref) + "__"
			local, ok := strings.CutPrefix(name, prefix)
			if !ok {
				local, ok = strings.CutPrefix(name, "re_"+prefix)
			}
			if ok {
				ref["name"] = local
				result, err := h.authorizedMCPRPC(r, p, spaceID, instance, "completion/complete", params)
				if err != nil {
					reply(nil, map[string]any{"code": -32000, "message": err.Error()})
					return
				}
				reply(json.RawMessage(result), nil)
				return
			}
		}
		reply(nil, map[string]any{"code": -32602, "message": "Unknown completion reference"})
	default:
		reply(nil, map[string]any{"code": -32601, "message": "method not found"})
	}
}

func (h *handler) googleProvisionGuide(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, 200, map[string]any{"steps": []string{"Create a Google Cloud project", "Enable the required Workspace APIs", "Create OAuth credentials with the displayed redirect URI", "Authorize the connector for an agent"}, "redirectUri": strings.TrimRight(h.deps.PublicURL, "/") + "/api/mcp/upstream-oauth/callback"})
}
func (h *handler) googleProvision(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Name                string  `json:"name"`
		AgentID             *string `json:"agentId"`
		OwnerAgentID        *string `json:"ownerAgentId"`
		SpaceID             *string `json:"spaceId"`
		InstallScope        string  `json:"installScope"`
		URL                 string  `json:"url"`
		Config, Credentials json.RawMessage
	}
	if httpx.DecodeJSON(r, &b) != nil {
		httpx.Error(w, 400, "invalid provision request")
		return
	}
	var body stdioImportBody
	if len(b.Config) > 0 && json.Unmarshal(b.Config, &body) != nil {
		httpx.Error(w, 400, "invalid config")
		return
	}
	if len(b.Credentials) > 0 {
		var credentials struct {
			Token       string            `json:"token"`
			AccessToken string            `json:"access_token"`
			Headers     map[string]string `json:"headers"`
		}
		if json.Unmarshal(b.Credentials, &credentials) != nil {
			httpx.Error(w, 400, "invalid credentials")
			return
		}
		body.Token = credentials.Token
		if body.Token == "" {
			body.Token = credentials.AccessToken
		}
		body.Headers = credentials.Headers
	}
	body.Name = b.Name
	body.URL = b.URL
	body.AgentID = b.AgentID
	if b.OwnerAgentID != nil {
		body.OwnerAgentID = b.OwnerAgentID
	}
	body.SpaceID = b.SpaceID
	if b.InstallScope != "" {
		body.InstallScope = b.InstallScope
	}
	body.Slug = "google-workspace"
	result, err := h.installMCP(r.Context(), principal(r), body)
	if err != nil {
		statusErr(w, err)
		return
	}
	httpx.JSON(w, 201, result)
}

func (h *handler) integrationPackages(w http.ResponseWriter, r *http.Request) {
	var rows []models.IntegrationPackage
	if e := h.deps.Gorm.WithContext(r.Context()).Order("name").Find(&rows).Error; e != nil {
		statusErr(w, e)
		return
	}
	out := []map[string]any{}
	for _, row := range rows {
		description := ""
		if row.Description != nil {
			description = *row.Description
		}
		out = append(out, map[string]any{"id": *row.ID, "slug": row.Slug, "name": row.Name, "description": description, "manifest": json.RawMessage(row.ManifestJSON), "createdAt": row.CreatedAt, "updatedAt": row.UpdatedAt})
	}
	httpx.JSON(w, 200, map[string]any{"packages": out})
}
func (h *handler) integrationPackage(w http.ResponseWriter, r *http.Request) {
	var pkg models.IntegrationPackage
	e := h.deps.Gorm.WithContext(r.Context()).Where("slug=?", chi.URLParam(r, "slug")).Take(&pkg).Error
	if errors.Is(e, gorm.ErrRecordNotFound) {
		statusErr(w, ErrNotFound)
		return
	}
	if e != nil {
		statusErr(w, e)
		return
	}
	description := ""
	if pkg.Description != nil {
		description = *pkg.Description
	}
	httpx.JSON(w, 200, map[string]any{"package": map[string]any{"id": *pkg.ID, "slug": pkg.Slug, "name": pkg.Name, "description": description, "manifest": json.RawMessage(pkg.ManifestJSON)}})
}

var _ = bytes.NewBuffer
