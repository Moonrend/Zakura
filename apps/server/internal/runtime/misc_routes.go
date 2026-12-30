// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var modelAuthLogins sync.Map

type modelAuthLogin struct {
	TenantID, UpstreamID, DeviceCode, TokenURL, ClientID           string
	Actor, Protocol, Kind, UserCode, State, Verifier, ConfigDigest string
	Flow                                                           *subscriptionFlow
	ExpiresAt                                                      time.Time
}

const (
	otelRateWindow            = time.Minute
	otelClientRequestLimit    = 60
	otelGlobalRequestLimit    = 600
	otelGlobalByteLimit       = 64 << 20
	otelMaxRateBuckets        = 512
	otelMaxBodyBytes          = 8 << 20
	otelMaxConcurrentIngest   = 8
	otelMaxConcurrentForwards = 4
)

var errOTelByteBudget = errors.New("OTel global byte budget exceeded")

type otelRateBucket struct {
	count   int
	resetAt time.Time
}

type otelGlobalBucket struct {
	count   int
	bytes   int64
	resetAt time.Time
}

type otelLimiter struct {
	sync.Mutex
	clients      map[string]otelRateBucket
	global       otelGlobalBucket
	ingestSlots  chan struct{}
	forwardSlots chan struct{}
}

func newOTelLimiter() *otelLimiter {
	return &otelLimiter{
		clients:      make(map[string]otelRateBucket),
		ingestSlots:  make(chan struct{}, otelMaxConcurrentIngest),
		forwardSlots: make(chan struct{}, otelMaxConcurrentForwards),
	}
}

func (l *otelLimiter) resetGlobal(now time.Time) {
	if !now.Before(l.global.resetAt) {
		l.global = otelGlobalBucket{resetAt: now.Add(otelRateWindow)}
	}
}

func (l *otelLimiter) rateLimited(key string, now time.Time) bool {
	l.Lock()
	defer l.Unlock()

	for existingKey, bucket := range l.clients {
		if !now.Before(bucket.resetAt) {
			delete(l.clients, existingKey)
		}
	}
	l.resetGlobal(now)
	if l.global.count >= otelGlobalRequestLimit {
		return true
	}

	bucket, ok := l.clients[key]
	if !ok {
		if len(l.clients) >= otelMaxRateBuckets {
			return true
		}
		bucket.resetAt = now.Add(otelRateWindow)
	}
	if bucket.count >= otelClientRequestLimit {
		return true
	}
	bucket.count++
	l.clients[key] = bucket
	l.global.count++
	return false
}

func (l *otelLimiter) bytesLimited(size int64, now time.Time) bool {
	l.Lock()
	defer l.Unlock()
	l.resetGlobal(now)
	if size < 0 || size > otelGlobalByteLimit-l.global.bytes {
		return true
	}
	l.global.bytes += size
	return false
}

type otelByteBudgetReader struct {
	reader io.Reader
	limits *otelLimiter
	now    func() time.Time
}

func (r *otelByteBudgetReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	if n > 0 && r.limits.bytesLimited(int64(n), r.now()) {
		return 0, errOTelByteBudget
	}
	return n, err
}

func acquireOTelSlot(slots chan struct{}) bool {
	select {
	case slots <- struct{}{}:
		return true
	default:
		return false
	}
}

func (h *handler) registerMisc(r chi.Router) {
	r.Get("/capabilities", h.capabilities)
	r.Get("/capabilities/web-fetch", h.getWebFetch)
	r.Put("/capabilities/web-fetch", h.putWebFetch)
	r.Get("/capabilities/web-search", h.getWebSearch)
	r.Put("/capabilities/web-search", h.putWebSearch)
	r.Patch("/instances/{id}/tools/{toolName}", h.patchInstanceTool)
	r.Post("/model-upstreams/{id}/auth/start", h.modelAuthStart)
	r.Post("/model-upstreams/{id}/auth/poll", h.modelAuthPoll)
	r.Post("/model-upstreams/{id}/auth/submit", h.modelAuthSubmit)
	r.Post("/model-upstreams/{id}/auth/cancel", h.modelAuthCancel)
	r.Post("/model-upstreams/{id}/auth/logout", h.modelAuthLogout)
	r.Get("/system/image-updates", h.imageUpdateList)
	r.Post("/system/image-updates/check", gated(perm.DevicesManage, h.imageUpdateCheck))
	r.Post("/system/image-updates/check-all", gated(perm.DevicesManage, h.imageUpdateCheckAll))
}
func (h *handler) getSetting(ctx context.Context, owner, key string) (map[string]any, error) {
	var row struct {
		Value string `gorm:"column:value"`
	}
	e := h.deps.Gorm.WithContext(ctx).Table("settings").Select("value").Where("owner_key=? AND key=?", owner, key).Take(&row).Error
	if e != nil {
		return map[string]any{}, e
	}
	raw, e := openSecretBox(h.deps.Secret, "setting:"+owner+":"+key, row.Value)
	if e != nil {
		return nil, e
	}
	var out map[string]any
	e = json.Unmarshal(raw, &out)
	return out, e
}
func (h *handler) putSetting(ctx context.Context, owner, key string, value map[string]any) error {
	raw, e := json.Marshal(value)
	if e != nil {
		return e
	}
	enc, e := secretBox(h.deps.Secret, "setting:"+owner+":"+key, raw)
	if e != nil {
		return e
	}
	res := h.deps.Gorm.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "owner_key"}, {Name: "key"}},
			DoUpdates: clause.AssignmentColumns([]string{"value"}),
		}).
		Table("settings").
		Create(map[string]any{"id": h.store.id(), "owner_key": owner, "key": key, "value": enc})
	return res.Error
}
func redactConfig(in map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range in {
		lower := strings.ToLower(k)
		if strings.Contains(lower, "key") || strings.Contains(lower, "token") || strings.Contains(lower, "secret") || strings.Contains(lower, "password") {
			if fmt.Sprint(v) != "" {
				out[k+"Configured"] = true
			}
			continue
		}
		out[k] = v
	}
	return out
}
func (h *handler) capabilities(w http.ResponseWriter, r *http.Request) {
	owner := "tenant:" + principal(r).TenantID
	fetch, _ := h.getSetting(r.Context(), owner, "web-fetch")
	search, _ := h.getSetting(r.Context(), owner, "web-search")
	if fetch["backends"] == nil {
		fetch["backends"] = map[string]any{}
	}
	if search["engines"] == nil {
		search["engines"] = map[string]any{}
	}
	platformDefaults := h.platformWebToolDefaults(r.Context())
	httpx.JSON(w, http.StatusOK, map[string]any{
		"webSearch":        map[string]any{"instance": capabilityInstance("web-search"), "engines": webSearchEngineMeta(), "config": redactConfig(search)},
		"webFetch":         map[string]any{"instance": capabilityInstance("web-fetch"), "backends": webFetchBackendMeta(), "config": redactConfig(fetch)},
		"platformServices": platformServiceCatalog, "platformDefaults": map[string]any{"autoManagedServices": platformDefaults.autoManagedServices, "multiTenant": h.deps.MultiTenant},
	})
}

func capabilityInstance(key string) map[string]any {
	return map[string]any{"id": "builtin:" + key, "status": "ready", "healthStatus": "healthy", "lastError": nil, "slug": key}
}

func webSearchEngineMeta() []map[string]any {
	return []map[string]any{
		{"id": "tavily", "name": "Tavily", "description": "Agent-focused search API", "requiresApiKey": true, "docsUrl": "https://tavily.com"},
		{"id": "serper", "name": "Serper", "description": "Google results through Serper.dev", "requiresApiKey": true, "docsUrl": "https://serper.dev"},
		{"id": "brave", "name": "Brave", "description": "Brave Search API", "requiresApiKey": true, "docsUrl": "https://brave.com/search/api/"},
		{"id": "jina", "name": "Jina Search", "description": "Jina search API", "requiresApiKey": false},
		{"id": "bing", "name": "Bing", "description": "Bing Web Search", "requiresApiKey": true},
		{"id": "searxng", "name": "SearXNG", "description": "Self-hosted metasearch", "requiresApiKey": false, "requiresBaseUrl": true},
	}
}
func webFetchBackendMeta() []map[string]any {
	return []map[string]any{
		{"id": "native", "name": "Native", "description": "Direct HTTP fetch", "requiresApiKey": false},
		{"id": "jina-reader", "name": "Jina Reader", "description": "Convert pages to Markdown", "requiresApiKey": false},
		{"id": "firecrawl", "name": "Firecrawl", "description": "Firecrawl extraction", "requiresApiKey": true},
		{"id": "crawl4ai", "name": "Crawl4AI", "description": "Self-hosted page extraction", "requiresApiKey": false, "requiresBaseUrl": true},
	}
}
func (h *handler) getCapability(w http.ResponseWriter, r *http.Request, key string) {
	cfg, e := h.getSetting(r.Context(), "tenant:"+principal(r).TenantID, key)
	if errors.Is(e, gorm.ErrRecordNotFound) {
		cfg = map[string]any{"enabled": false}
		e = nil
	}
	if e != nil {
		statusErr(w, e)
		return
	}
	result := map[string]any{"instance": capabilityInstance(key), "config": redactConfig(cfg)}
	if key == "web-search" {
		result["engines"] = webSearchEngineMeta()
	} else {
		result["backends"] = webFetchBackendMeta()
	}
	httpx.JSON(w, http.StatusOK, result)
}
func (h *handler) putCapability(w http.ResponseWriter, r *http.Request, key string) {
	if !requireInteractivePermission(w, r, perm.PluginsManage) {
		return
	}
	var cfg map[string]any
	if httpx.DecodeJSON(r, &cfg) != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	if endpoint, ok := cfg["endpoint"].(string); ok && endpoint != "" {
		if _, e := h.providerURL(endpoint, ""); e != nil {
			statusErr(w, e)
			return
		}
	}
	e := h.putSetting(r.Context(), "tenant:"+principal(r).TenantID, key, cfg)
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"ok": true, "instance": capabilityInstance(key), "config": redactConfig(cfg)})
}
func (h *handler) getWebFetch(w http.ResponseWriter, r *http.Request) {
	h.getCapability(w, r, "web-fetch")
}
func (h *handler) putWebFetch(w http.ResponseWriter, r *http.Request) {
	h.putCapability(w, r, "web-fetch")
}
func (h *handler) getWebSearch(w http.ResponseWriter, r *http.Request) {
	h.getCapability(w, r, "web-search")
}
func (h *handler) putWebSearch(w http.ResponseWriter, r *http.Request) {
	h.putCapability(w, r, "web-search")
}
func (h *handler) patchInstanceTool(w http.ResponseWriter, r *http.Request) {
	if !requireInteractivePermission(w, r, perm.PluginsManage) {
		return
	}
	p := principal(r)
	inst, e := h.getInstance(r.Context(), p.TenantID, chi.URLParam(r, "id"))
	if e != nil {
		statusErr(w, e)
		return
	}
	var b struct {
		Enabled  bool   `json:"enabled"`
		Approval string `json:"approval"`
	}
	if httpx.DecodeJSON(r, &b) != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	cfg := map[string]any{}
	_ = json.Unmarshal(inst.Config, &cfg)
	tools, _ := cfg["tools"].(map[string]any)
	if tools == nil {
		tools = map[string]any{}
	}
	tools[chi.URLParam(r, "toolName")] = map[string]any{"enabled": b.Enabled, "approval": b.Approval}
	cfg["tools"] = tools
	raw, _ := json.Marshal(cfg)
	e = h.deps.Gorm.WithContext(r.Context()).Model(&models.ComponentInstance{}).Where("tenant_id=? AND id=?", p.TenantID, inst.ID).Updates(map[string]any{"config_json": string(raw), "updated_at": runtimeTimeString(h.store.now())}).Error
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 200, map[string]any{"tool": tools[chi.URLParam(r, "toolName")]})
}

var modelCredentialKeys = []string{"apiKey", "accessToken", "refreshToken", "clientSecret"}

func maskedModelCredential(value string) bool {
	value = strings.TrimSpace(value)
	return value != "" && strings.Trim(value, "*•●·") == ""
}

func protectModelConfig(secret []byte, tenant, id string, cfg map[string]any, oldEnvelope string) error {
	delete(cfg, "credentialEnc") // Only a stored envelope, never a client envelope, is trusted.
	merged := map[string]string{}
	if oldEnvelope != "" {
		raw, err := openSecretBox(secret, "model:"+tenant+":"+id, oldEnvelope)
		if err != nil {
			return errors.New("cannot decrypt upstream credentials")
		}
		if json.Unmarshal(raw, &merged) != nil || merged == nil {
			return errors.New("invalid encrypted upstream credentials")
		}
	}
	clearAll, _ := cfg["clearCredentials"].(bool)
	delete(cfg, "clearCredentials")
	changed := clearAll
	if clearAll {
		merged = map[string]string{}
	}
	for _, key := range modelCredentialKeys {
		flag := "has" + strings.ToUpper(key[:1]) + key[1:]
		clearKey := "clear" + strings.ToUpper(key[:1]) + key[1:]
		clear, _ := cfg[clearKey].(bool)
		delete(cfg, clearKey)
		v, exists := cfg[key]
		delete(cfg, key)
		delete(cfg, flag)
		if clear {
			delete(merged, key)
			changed = true
		} else if exists && v != nil {
			s, ok := v.(string)
			if !ok {
				return errors.New("credential must be a string")
			}
			if strings.TrimSpace(s) != "" && !maskedModelCredential(s) {
				merged[key] = s
				changed = true
			}
		}
		cfg[flag] = merged[key] != ""
	}
	if len(merged) == 0 {
		return nil
	}
	if !changed && oldEnvelope != "" {
		cfg["credentialEnc"] = oldEnvelope
		return nil
	}
	enc, err := secretBox(secret, "model:"+tenant+":"+id, rawJSON(merged))
	if err != nil {
		return err
	}
	cfg["credentialEnc"] = enc
	return nil
}
func (h *handler) modelAuthConfig(ctx context.Context, tenant, id string) (Upstream, map[string]any, error) {
	u, e := h.store.GetUpstream(ctx, tenant, id)
	if e != nil {
		return u, nil, e
	}
	cfg := map[string]any{}
	if json.Unmarshal(u.Config, &cfg) != nil || cfg == nil {
		return u, nil, errors.New("invalid provider configuration")
	}
	return u, cfg, nil
}
func (h *handler) modelAuthStart(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !requireInteractivePermission(w, r, perm.ModelsManage) {
		return
	}
	p := principal(r)
	u, cfg, e := h.modelAuthConfig(r.Context(), p.TenantID, chi.URLParam(r, "id"))
	if e != nil {
		statusErr(w, e)
		return
	}
	deviceURL, _ := cfg["deviceAuthorizationUrl"].(string)
	clientID, _ := cfg["clientId"].(string)
	tokenURL, _ := cfg["tokenUrl"].(string)
	if subscriptionKind(u.Protocol) != "" {
		if !subscriptionBaseAllowed(u.Protocol, gwStr(cfg["baseUrl"])) {
			httpx.Error(w, 400, "订阅授权仅支持官方服务地址")
			return
		}
		if u.Protocol != "grok-build" {
			h.startSubscription(w, r, u)
			return
		}
		deviceURL, tokenURL, clientID = grokDeviceURL, grokTokenURL, grokClientID
		cfg["scope"] = "openid profile email offline_access grok-cli:access api:access"
	}
	if deviceURL == "" || clientID == "" || tokenURL == "" {
		httpx.Error(w, 400, "deviceAuthorizationUrl, tokenUrl and clientId required in upstream config")
		return
	}
	deviceTarget, e := h.providerURL(deviceURL, "")
	if e != nil {
		statusErr(w, e)
		return
	}
	if tokenURL != "" {
		if _, e := h.providerURL(tokenURL, ""); e != nil {
			statusErr(w, e)
			return
		}
	}
	form := url.Values{"client_id": []string{clientID}}
	if scope, _ := cfg["scope"].(string); scope != "" {
		form.Set("scope", scope)
	}
	req, e := http.NewRequestWithContext(r.Context(), http.MethodPost, deviceTarget.String(), strings.NewReader(form.Encode()))
	if e != nil {
		statusErr(w, e)
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, e := h.service.gateway.providerHTTPClient().Do(req)
	if e != nil {
		httpx.Error(w, 502, e.Error())
		return
	}
	defer resp.Body.Close()
	limit := int64(1 << 20)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		limit = maxProviderErrorResponse
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, limit))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		httpx.Error(w, 502, fmt.Sprintf("设备授权服务拒绝申请（HTTP %d）", resp.StatusCode))
		return
	}
	var device struct {
		DeviceCode              string `json:"device_code"`
		UserCode                string `json:"user_code"`
		VerificationURI         string `json:"verification_uri"`
		VerificationURIComplete string `json:"verification_uri_complete"`
		Interval                int    `json:"interval"`
		ExpiresIn               int    `json:"expires_in"`
	}
	if json.Unmarshal(raw, &device) != nil || device.DeviceCode == "" {
		httpx.Error(w, http.StatusBadGateway, "invalid device authorization response")
		return
	}
	if device.Interval <= 0 {
		device.Interval = 5
	}
	if device.ExpiresIn <= 0 {
		device.ExpiresIn = 600
	}
	verification := device.VerificationURIComplete
	if verification == "" {
		verification = device.VerificationURI
	}
	if !validSubscriptionURL(verification, u.Protocol) || device.UserCode == "" {
		httpx.Error(w, 502, "设备授权服务没有返回有效的验证地址或设备码")
		return
	}
	device.ExpiresIn = min(device.ExpiresIn, 3600)
	loginID := h.registerModelLogin(r, u, modelAuthLogin{Kind: "device", DeviceCode: device.DeviceCode, TokenURL: tokenURL, ClientID: clientID, Flow: &subscriptionFlow{interval: device.Interval}}, device.ExpiresIn)
	httpx.JSON(w, http.StatusOK, map[string]any{"loginId": loginID, "kind": "device", "status": "pending", "userCode": device.UserCode, "verificationUrl": verification, "interval": device.Interval, "expiresIn": device.ExpiresIn})
}
func (h *handler) modelAuthPoll(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !requireInteractivePermission(w, r, perm.ModelsManage) {
		return
	}
	p := principal(r)
	id := chi.URLParam(r, "id")
	u, cfg, e := h.modelAuthConfig(r.Context(), p.TenantID, id)
	if e != nil {
		statusErr(w, e)
		return
	}
	var b struct {
		LoginID string `json:"loginId"`
	}
	if httpx.DecodeJSON(r, &b) != nil || b.LoginID == "" {
		httpx.Error(w, 400, "loginId required")
		return
	}
	rawLogin, ok := modelAuthLogins.Load(b.LoginID)
	if !ok {
		httpx.Error(w, http.StatusNotFound, "login not found")
		return
	}
	login := rawLogin.(modelAuthLogin)
	if !login.matches(r, u) || (login.Kind != "device" && login.Kind != "sdk") {
		httpx.Error(w, http.StatusNotFound, "login not found")
		return
	}
	if h.store.now().After(login.ExpiresAt) {
		login.close(b.LoginID)
		httpx.JSON(w, http.StatusOK, map[string]any{"loginId": b.LoginID, "kind": "device", "status": "error", "error": "login expired"})
		return
	}
	if !login.Flow.busy.TryLock() {
		httpx.Error(w, 409, "正在确认本次登录")
		return
	}
	defer login.Flow.busy.Unlock()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(login.Flow.ctx, cancel)
	defer stop()
	if login.Protocol == "codex" || login.Protocol == "cursor" {
		h.pollSubscription(w, r.WithContext(ctx), u, cfg, b.LoginID, login)
		return
	}
	tokenURL, clientID := login.TokenURL, login.ClientID
	if tokenURL == "" || clientID == "" {
		httpx.Error(w, 400, "token endpoint is not configured")
		return
	}
	tokenTarget, e := h.providerURL(tokenURL, "")
	if e != nil {
		statusErr(w, e)
		return
	}
	form := url.Values{"grant_type": []string{"urn:ietf:params:oauth:grant-type:device_code"}, "device_code": []string{login.DeviceCode}, "client_id": []string{clientID}}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, tokenTarget.String(), strings.NewReader(form.Encode()))
	if e != nil {
		statusErr(w, e)
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, e := h.service.gateway.providerHTTPClient().Do(req)
	if e != nil {
		if errors.Is(e, context.Canceled) {
			httpx.Error(w, 409, "poll cancelled")
			return
		}
		httpx.Error(w, 502, e.Error())
		return
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var oauthErr map[string]any
		_ = json.Unmarshal(raw, &oauthErr)
		errCode, _ := oauthErr["error"].(string)
		if errCode == "authorization_pending" || errCode == "slow_down" {
			if errCode == "slow_down" {
				login.Flow.interval += 5
			}
			httpx.JSON(w, http.StatusOK, map[string]any{"loginId": b.LoginID, "kind": "device", "status": "pending", "interval": login.Flow.interval})
			return
		}
		login.close(b.LoginID)
		httpx.JSON(w, http.StatusOK, map[string]any{"loginId": b.LoginID, "kind": "device", "status": "error", "error": "设备授权被拒绝或已过期，请重新登录。"})
		return
	}
	var token subscriptionToken
	if json.Unmarshal(raw, &token) != nil {
		httpx.Error(w, 502, "invalid token response")
		return
	}
	h.finishSubscription(w, r, u, cfg, b.LoginID, login, token)
}
func (h *handler) modelAuthSubmit(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !requireInteractivePermission(w, r, perm.ModelsManage) {
		return
	}
	p := principal(r)
	id := chi.URLParam(r, "id")
	u, cfg, e := h.modelAuthConfig(r.Context(), p.TenantID, id)
	if e != nil {
		statusErr(w, e)
		return
	}
	var b map[string]any
	if httpx.DecodeJSON(r, &b) != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	h.submitSubscription(w, r, u, cfg, b)
}
func (h *handler) modelAuthCancel(w http.ResponseWriter, r *http.Request) {
	if !requireInteractivePermission(w, r, perm.ModelsManage) {
		return
	}
	p := principal(r)
	id := chi.URLParam(r, "id")
	var b struct {
		LoginID string `json:"loginId"`
	}
	_ = json.NewDecoder(r.Body).Decode(&b)
	if b.LoginID != "" {
		if rawLogin, ok := modelAuthLogins.Load(b.LoginID); ok {
			login := rawLogin.(modelAuthLogin)
			if login.TenantID == p.TenantID && login.UpstreamID == id && login.Actor == subscriptionActor(r) {
				login.close(b.LoginID)
			}
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"loginId": b.LoginID, "kind": "device", "status": "cancelled"})
}
func (h *handler) modelAuthLogout(w http.ResponseWriter, r *http.Request) {
	if !requireInteractivePermission(w, r, perm.ModelsManage) {
		return
	}
	p := principal(r)
	id := chi.URLParam(r, "id")
	u, cfg, e := h.modelAuthConfig(r.Context(), p.TenantID, id)
	if e != nil {
		statusErr(w, e)
		return
	}
	delete(cfg, "credentialEnc")
	delete(cfg, "oauthExpiresAt")
	modelAuthLogins.Range(func(key, value any) bool {
		login := value.(modelAuthLogin)
		if login.TenantID == p.TenantID && login.UpstreamID == id {
			login.close(key.(string))
		}
		return true
	})
	for _, key := range modelCredentialKeys {
		delete(cfg, key)
		cfg["has"+strings.ToUpper(key[:1])+key[1:]] = false
	}
	raw, _ := json.Marshal(cfg)
	status := "auth_required"
	if u.Status == "disabled" {
		status = u.Status
	}
	result := h.deps.Gorm.WithContext(r.Context()).Model(&models.ModelUpstream{}).Where("tenant_id=? AND id=? AND config_json=? AND status=?", p.TenantID, id, string(u.Config), u.Status).Updates(map[string]any{"config_json": string(raw), "status": status, "updated_at": runtimeTimeString(h.store.now())})
	if result.Error == nil && result.RowsAffected != 1 {
		httpx.Error(w, 409, "登录配置已改变，请刷新后重试")
		return
	}
	e = result.Error
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
}

func (h *handler) getOTelConfig(w http.ResponseWriter, r *http.Request) {
	endpoint := strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_LOGS_ENDPOINT"))
	destination := any(nil)
	if parsed, err := url.Parse(endpoint); err == nil && endpoint != "" {
		destination = parsed.Host
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"enabled": true, "ingest": "/api/otel/v1/logs", "collector": endpoint != "", "dest": destination,
	})
}
func (h *handler) ingestOTelLogs(w http.ResponseWriter, r *http.Request) {
	actor, ok := httpx.PrincipalFrom(r.Context())
	if !ok || actor.UserID == "" || actor.TenantID == "" {
		httpx.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if h.otelLimits.rateLimited(otelRateIdentity(actor), h.store.now()) {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	if !acquireOTelSlot(h.otelLimits.ingestSlots) {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	defer func() { <-h.otelLimits.ingestSlots }()

	body := &otelByteBudgetReader{
		reader: http.MaxBytesReader(w, r.Body, otelMaxBodyBytes),
		limits: h.otelLimits,
		now:    h.store.now,
	}
	raw, err := io.ReadAll(body)
	if err != nil {
		if errors.Is(err, errOTelByteBudget) {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		httpx.Error(w, 413, "payload too large")
		return
	}
	var payload map[string]any
	if json.Unmarshal(raw, &payload) != nil {
		httpx.Error(w, 400, "invalid OTLP JSON")
		return
	}
	if !filterAndStampOTel(payload, actor.UserID, actor.TenantID) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	endpoint := strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_LOGS_ENDPOINT"))
	if endpoint != "" {
		stamped, _ := json.Marshal(payload)
		if acquireOTelSlot(h.otelLimits.forwardSlots) {
			go func() {
				defer func() { <-h.otelLimits.forwardSlots }()
				h.forwardOTel(endpoint, stamped)
			}()
		}
	}
	w.WriteHeader(http.StatusAccepted)
}

func otelRateIdentity(actor httpx.Principal) string {
	if actor.APIKey {
		return "api-key\x00" + actor.TenantID + "\x00" + actor.APIKeyID
	}
	return "user\x00" + actor.TenantID + "\x00" + actor.UserID
}

func filterAndStampOTel(payload map[string]any, userID, tenantID string) bool {
	resourceLogs, _ := payload["resourceLogs"].([]any)
	hasError := false
	for _, rawResource := range resourceLogs {
		resource, _ := rawResource.(map[string]any)
		if resource == nil {
			continue
		}
		resourceInfo, _ := resource["resource"].(map[string]any)
		if resourceInfo == nil {
			resourceInfo = map[string]any{}
			resource["resource"] = resourceInfo
		}
		resourceInfo["attributes"] = stampOTelAttributes(resourceInfo["attributes"], userID, tenantID)
		scopeLogs, _ := resource["scopeLogs"].([]any)
		for _, rawScope := range scopeLogs {
			scope, _ := rawScope.(map[string]any)
			records, _ := scope["logRecords"].([]any)
			filtered := make([]any, 0, len(records))
			for _, rawRecord := range records {
				record, _ := rawRecord.(map[string]any)
				severityText := strings.ToLower(fmt.Sprint(record["severityText"]))
				severityNumber, _ := record["severityNumber"].(float64)
				if severityNumber < 17 && severityText != "error" && severityText != "fatal" {
					continue
				}
				hasError = true
				record["attributes"] = stampOTelAttributes(record["attributes"], userID, tenantID)
				filtered = append(filtered, record)
			}
			scope["logRecords"] = filtered
		}
	}
	return hasError
}

func stampOTelAttributes(raw any, userID, tenantID string) []any {
	values, _ := raw.([]any)
	out := make([]any, 0, len(values)+2)
	for _, value := range values {
		entry, _ := value.(map[string]any)
		key, _ := entry["key"].(string)
		if key != "user.id" && key != "tenant.id" {
			out = append(out, value)
		}
	}
	out = append(out,
		map[string]any{"key": "user.id", "value": map[string]any{"stringValue": userID}},
		map[string]any{"key": "tenant.id", "value": map[string]any{"stringValue": tenantID}},
	)
	return out
}

func (h *handler) forwardOTel(endpoint string, body []byte) {
	ctx, cancel := context.WithTimeout(h.deps.RunContext(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	for _, pair := range strings.Split(os.Getenv("OTEL_EXPORTER_OTLP_HEADERS"), ",") {
		key, value, ok := strings.Cut(pair, "=")
		if ok && strings.TrimSpace(key) != "" {
			req.Header.Set(strings.TrimSpace(key), strings.TrimSpace(value))
		}
	}
	response, err := h.service.gateway.client.Do(req)
	if err == nil {
		defer response.Body.Close()
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
	}
}

func (h *handler) imageUpdateList(w http.ResponseWriter, r *http.Request) {
	result := h.globalImageUpdates(r.Context(), principal(r).TenantID, false)
	httpx.JSON(w, http.StatusOK, result)
}
func (h *handler) imageUpdateCheck(w http.ResponseWriter, r *http.Request) {
	var body struct {
		NodeID            string `json:"nodeId"`
		AllowPullFallback bool   `json:"allowPullFallback"`
	}
	if httpx.DecodeJSON(r, &body) != nil || body.NodeID == "" {
		httpx.Error(w, http.StatusBadRequest, "nodeId required")
		return
	}
	result, err := h.checkNodeImages(r.Context(), principal(r).TenantID, body.NodeID, body.AllowPullFallback)
	if err != nil {
		httpx.Error(w, http.StatusBadGateway, err.Error())
		return
	}
	httpx.JSON(w, http.StatusOK, result)
}
func (h *handler) imageUpdateCheckAll(w http.ResponseWriter, r *http.Request) {
	result := h.globalImageUpdates(r.Context(), principal(r).TenantID, true)
	httpx.JSON(w, http.StatusOK, result)
}
func (h *handler) globalImageUpdates(ctx context.Context, tenant string, pull bool) map[string]any {
	var ids []struct {
		ID         string `gorm:"column:id"`
		Generation int64  `gorm:"column:connection_generation"`
	}
	if err := h.deps.Gorm.WithContext(ctx).Table("runtime_nodes").Select("id,connection_generation").Where("(tenant_id=? OR is_shared=TRUE) AND kind<>'local'", tenant).Order("name").Find(&ids).Error; err != nil {
		return map[string]any{"hasUpdates": false, "hasRunningStale": false, "hasErrors": true, "nodes": []any{}}
	}
	nodes := []map[string]any{}
	hasUpdates, hasStale, hasErrors := false, false, false
	for _, candidate := range ids {
		id := candidate.ID
		if h.hub.current(id, candidate.Generation) == nil {
			continue
		}
		node, e := h.checkNodeImages(ctx, tenant, id, pull)
		if e != nil {
			hasErrors = true
			node = map[string]any{"nodeId": id, "error": e.Error(), "entries": []any{}, "checkedAt": h.store.now().UnixMilli(), "hasUpdates": false, "hasRunningStale": false}
		}
		if v, _ := node["hasUpdates"].(bool); v {
			hasUpdates = true
		}
		if v, _ := node["hasRunningStale"].(bool); v {
			hasStale = true
		}
		if v, _ := node["hasErrors"].(bool); v {
			hasErrors = true
		}
		nodes = append(nodes, node)
	}
	return map[string]any{"hasUpdates": hasUpdates, "hasRunningStale": hasStale, "hasErrors": hasErrors, "nodes": nodes}
}
func (h *handler) checkNodeImages(ctx context.Context, tenant, nodeID string, pull bool) (map[string]any, error) {
	var node struct {
		Name       string `gorm:"column:name"`
		Status     string `gorm:"column:status"`
		Kind       string `gorm:"column:kind"`
		Generation int64  `gorm:"column:connection_generation"`
		IsShared   bool   `gorm:"column:is_shared"`
	}
	if err := h.deps.Gorm.WithContext(ctx).Table("runtime_nodes").Select("name,status,kind,is_shared,connection_generation").Where("(tenant_id=? OR is_shared=TRUE) AND id=?", tenant, nodeID).Take(&node).Error; err != nil {
		return nil, err
	}
	name, status, kind, shared := node.Name, node.Status, node.Kind, node.IsShared
	images := []string{}
	if err := h.deps.Gorm.WithContext(ctx).Model(&models.Space{}).Where("tenant_id=? AND runtime_node_id=? AND workspace_image IS NOT NULL", tenant, nodeID).Distinct().Pluck("workspace_image", &images).Error; err != nil {
		return nil, err
	}
	session := h.hub.current(nodeID, node.Generation)
	if session == nil {
		return nil, fmt.Errorf("runtime node agent is offline")
	}
	status = runnerStatus(status, session)
	if pull {
		for _, image := range images {
			_ = session.call(ctx, "docker.pull", map[string]any{"image": image}, nil)
		}
	}
	var entries []map[string]any
	if err := session.call(ctx, "docker.images", map[string]any{"images": images}, &entries); err != nil {
		return nil, err
	}
	updates, stale, errs := false, false, false
	for _, entry := range entries {
		entry["kind"] = "workspace"
		available, _ := entry["runningStale"].(bool)
		entry["updateAvailable"] = available
		if available {
			updates = true
			stale = true
		}
		if entry["error"] != nil && fmt.Sprint(entry["error"]) != "" {
			errs = true
		}
	}
	access := "owned"
	if shared {
		access = "shared"
	}
	return map[string]any{"nodeId": nodeID, "nodeName": name, "nodeStatus": status, "nodeKind": kind, "access": access, "entries": entries, "checkedAt": h.store.now().UnixMilli(), "hasUpdates": updates, "hasRunningStale": stale, "hasErrors": errs}, nil
}
