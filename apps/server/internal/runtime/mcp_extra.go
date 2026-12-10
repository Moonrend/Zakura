// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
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
	if p.APIKey && (p.SpaceID != "" || p.AgentID != "") {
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
		SpaceID  *string  `json:"spaceId"`
		SpaceIDs []string `json:"spaceIds"`
		Keys     []string `json:"keys"`
		Start    *bool    `json:"start"`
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
		req, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, target.String(), nil)
		resp, e := h.service.gateway.providerHTTPClient().Do(req)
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

type oauthState struct {
	TenantID, UserID, InstanceID, MCPURL, TokenEndpoint, ClientID, ClientSecret, RedirectURI string
	Expires                                                                                  int64
}

func (h *handler) signOAuthState(state oauthState) string {
	raw, _ := json.Marshal(state)
	mac := hmac.New(sha256.New, h.deps.Secret)
	mac.Write(raw)
	return base64.RawURLEncoding.EncodeToString(raw) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
func (h *handler) parseOAuthState(value string) (oauthState, error) {
	parts := strings.Split(value, ".")
	if len(parts) != 2 {
		return oauthState{}, errors.New("invalid state")
	}
	raw, e := base64.RawURLEncoding.DecodeString(parts[0])
	if e != nil {
		return oauthState{}, e
	}
	sig, e := base64.RawURLEncoding.DecodeString(parts[1])
	if e != nil {
		return oauthState{}, e
	}
	mac := hmac.New(sha256.New, h.deps.Secret)
	mac.Write(raw)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return oauthState{}, errors.New("invalid state signature")
	}
	var state oauthState
	if json.Unmarshal(raw, &state) != nil || state.Expires < h.store.now().Unix() {
		return oauthState{}, errors.New("expired state")
	}
	return state, nil
}
func (h *handler) mcpOAuthStart(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	var b struct{ MCPURL, InstanceID, AuthorizationEndpoint, TokenEndpoint, ClientID, ClientSecret, Scope string }
	if httpx.DecodeJSON(r, &b) != nil || b.MCPURL == "" {
		httpx.Error(w, 400, "mcpUrl required")
		return
	}
	if b.InstanceID != "" {
		inst, err := h.getMCPInstance(r.Context(), p.TenantID, b.InstanceID)
		if err != nil {
			statusErr(w, err)
			return
		}
		if _, err = h.authorizeStoredMCPInstance(r.Context(), p, inst); err != nil {
			statusErr(w, err)
			return
		}
		var cfg struct {
			URL string `json:"url"`
		}
		_ = json.Unmarshal(inst.Config, &cfg)
		if cfg.URL != b.MCPURL {
			httpx.Error(w, 400, "OAuth URL must match the stored instance")
			return
		}
	}
	mcpURL, e := h.providerURL(b.MCPURL, "")
	if e != nil {
		statusErr(w, e)
		return
	}
	if b.AuthorizationEndpoint == "" || b.TokenEndpoint == "" {
		u, _ := url.Parse(mcpURL.String())
		metadataURL := u.Scheme + "://" + u.Host + "/.well-known/oauth-authorization-server"
		req, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, metadataURL, nil)
		resp, e := h.service.gateway.providerHTTPClient().Do(req)
		if e != nil {
			httpx.Error(w, 502, e.Error())
			return
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		var meta struct {
			AuthorizationEndpoint string `json:"authorization_endpoint"`
			TokenEndpoint         string `json:"token_endpoint"`
		}
		if json.Unmarshal(raw, &meta) != nil {
			httpx.Error(w, 502, "invalid OAuth metadata")
			return
		}
		b.AuthorizationEndpoint, b.TokenEndpoint = meta.AuthorizationEndpoint, meta.TokenEndpoint
	}
	if b.ClientID == "" {
		httpx.Error(w, 400, "clientId required")
		return
	}
	redirect := strings.TrimRight(h.deps.PublicURL, "/") + "/api/mcp/upstream-oauth/callback"
	state := h.signOAuthState(oauthState{TenantID: p.TenantID, UserID: p.UserID, InstanceID: b.InstanceID, MCPURL: b.MCPURL, TokenEndpoint: b.TokenEndpoint, ClientID: b.ClientID, ClientSecret: b.ClientSecret, RedirectURI: redirect, Expires: h.store.now().Add(10 * time.Minute).Unix()})
	auth, e := url.Parse(b.AuthorizationEndpoint)
	if e != nil {
		statusErr(w, e)
		return
	}
	q := auth.Query()
	q.Set("response_type", "code")
	q.Set("client_id", b.ClientID)
	q.Set("redirect_uri", redirect)
	q.Set("state", state)
	if b.Scope != "" {
		q.Set("scope", b.Scope)
	}
	auth.RawQuery = q.Encode()
	httpx.JSON(w, 200, map[string]any{"authorizeUrl": auth.String(), "state": state, "redirectUri": redirect})
}
func (h *handler) mcpOAuthCallback(w http.ResponseWriter, r *http.Request) {
	state, e := h.parseOAuthState(r.URL.Query().Get("state"))
	if e != nil {
		httpx.Error(w, 400, e.Error())
		return
	}
	code := r.URL.Query().Get("code")
	if code == "" {
		httpx.Error(w, 400, "code required")
		return
	}
	form := url.Values{"grant_type": []string{"authorization_code"}, "code": []string{code}, "redirect_uri": []string{state.RedirectURI}, "client_id": []string{state.ClientID}}
	if state.ClientSecret != "" {
		form.Set("client_secret", state.ClientSecret)
	}
	req, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, state.TokenEndpoint, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, e := h.service.gateway.providerHTTPClient().Do(req)
	if e != nil {
		httpx.Error(w, 502, e.Error())
		return
	}
	limit := int64(2 << 20)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		limit = maxMCPErrorBytes
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, limit))
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		httpx.Error(w, 502, boundedMCPErrorDetail(raw))
		return
	}
	var token map[string]any
	if json.Unmarshal(raw, &token) != nil {
		httpx.Error(w, 502, "invalid token response")
		return
	}
	if state.InstanceID != "" {
		enc, e := secretBox(h.deps.Secret, "mcp:"+state.InstanceID, raw)
		if e != nil {
			statusErr(w, e)
			return
		}
		secret, _ := json.Marshal(map[string]any{"enc": enc})
		e = h.deps.Gorm.WithContext(r.Context()).Model(&models.ComponentInstance{}).Where("tenant_id=? AND id=?", state.TenantID, state.InstanceID).Updates(map[string]any{"secret_json": string(secret), "updated_at": runtimeTimeString(h.store.now())}).Error
		if e != nil {
			statusErr(w, e)
			return
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	io.WriteString(w, "<!doctype html><title>Zakura OAuth</title><p>Authorization completed. You may close this window.</p>")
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
	Watching bool
	Elicit   bool
	Pending  map[string]chan json.RawMessage
	Done     chan struct{}
	Owner    mcpSessionOwner
	Expires  time.Time
}

func (h *handler) createSpaceMCPSession(owner mcpSessionOwner, elicit bool) string {
	h.mcpMu.Lock()
	defer h.mcpMu.Unlock()
	if h.mcpSessions == nil {
		h.mcpSessions = map[string]spaceMCPSession{}
	}
	now := h.store.now()
	if !now.Before(h.mcpNextSweep) {
		h.mcpNextSweep = now.Add(time.Minute)
		for id, session := range h.mcpSessions {
			if session.Expires.Before(now) {
				if session.Done != nil {
					close(session.Done)
				}
				delete(h.mcpSessions, id)
			}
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
	for range min(4, len(instances)) {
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
	var rows []struct {
		ID string `gorm:"column:id"`
	}
	if err := h.deps.Gorm.WithContext(r.Context()).Raw(`SELECT DISTINCT i.id AS id FROM component_instances i JOIN agent_bindings b ON b.instance_id=i.id AND b.tenant_id=i.tenant_id WHERE i.tenant_id=? AND b.space_id=? AND b.agent_id IS NULL AND i.component_type='mcp' AND i.status IN ('ready','running') ORDER BY i.id`, p.TenantID, spaceID).Scan(&rows).Error; err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	out := make([]mcpInstance, 0, len(ids))
	for _, id := range ids {
		if !policies.instanceAllowed(id) {
			continue
		}
		if instance, err := h.getMCPInstance(r.Context(), p.TenantID, id); err == nil {
			if _, stdio := stdioBodyFromConfig(instance.Config); stdio {
				owner, e := h.mcpOwnerSpace(r.Context(), instance)
				if e != nil || owner != spaceID {
					continue
				}
			}
			out = append(out, instance)
		}
	}
	return h.appendImageMCPInstances(r.Context(), p.TenantID, policies, out)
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
	if r.Header.Get("Authorization") == "" {
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata="%s/.well-known/oauth-protected-resource/mcp"`, strings.TrimRight(h.deps.PublicURL, "/")))
	}
	if fields := strings.Fields(r.Header.Get("Authorization")); len(fields) == 2 && strings.EqualFold(fields[0], "Bearer") && strings.HasPrefix(fields[1], "acpm_") {
		h.acpMCPGateway(w, r)
		return
	}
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
	if req.Method == "initialize" {
		if sessionID != "" {
			httpx.JSON(w, http.StatusBadRequest, map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32000, "message": "initialize must not reuse a session"}})
			return
		}
		params, _ := req.Params.(map[string]any)
		caps, _ := params["capabilities"].(map[string]any)
		_, elicit := caps["elicitation"].(map[string]any)
		sessionID = h.createSpaceMCPSession(owner, elicit)
		w.Header().Set("Mcp-Session-Id", sessionID)
	} else if req.Method != "ping" && !h.validateSpaceMCPSession(sessionID, owner) {
		httpx.JSON(w, http.StatusBadRequest, map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32000, "message": "Invalid or missing session ID"}})
		return
	}
	if req.Method == "notifications/initialized" {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	var relay *mcpCallRelay
	reply := func(result any, rpcErr any) {
		response := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		if rpcErr != nil {
			response["error"] = rpcErr
		} else {
			response["result"] = result
		}
		if relay != nil && relay.started {
			_ = relay.emit(response)
			return
		}
		httpx.JSON(w, 200, response)
	}
	switch req.Method {
	case "initialize":
		reply(map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{"listChanged": true}, "resources": map[string]any{"subscribe": false, "listChanged": false}, "prompts": map[string]any{"listChanged": false}, "completions": map[string]any{}}, "serverInfo": map[string]any{"name": "zakura", "version": "go-rewrite"}}, nil)
	case "ping":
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
				definition = directBuiltin("tool_search", TOOL_SEARCH_DESCRIPTION, toolDiscoveryProperties())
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
			pms.Name, pms.Arguments = call.Name, call.Arguments
		}
		if native := strings.TrimPrefix(pms.Name, "re_"); mcpSpaceBuiltin(native) || mcpAgentBuiltin(native) {
			result, err := h.callMCPBuiltin(r, p, spaceID, native, pms.Arguments)
			if err != nil {
				reply(map[string]any{"isError": true, "content": []map[string]any{{"type": "text", "text": err.Error()}}}, nil)
				return
			}
			reply(mcpStructuredResult(json.RawMessage(result)), nil)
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
				item["_meta"] = map[string]any{"instanceId": instance.ID, "providerId": instance.Ref}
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
					item["_meta"] = map[string]any{"instanceId": instance.ID, "localName": local}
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
		SpaceID             *string `json:"spaceId"`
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
	body.SpaceID = b.SpaceID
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
