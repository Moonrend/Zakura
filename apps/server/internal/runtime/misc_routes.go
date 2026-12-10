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
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var modelAuthLogins sync.Map

type modelAuthLogin struct {
	ctx                                                  context.Context
	cancel                                               context.CancelFunc
	updatedAt                                            time.Time
	mu                                                   sync.Mutex
	UserCode, VerificationURL, Protocol                  string
	Interval                                             int
	NextPoll                                             time.Time
	TenantID, UpstreamID, DeviceCode, TokenURL, ClientID string
	ExpiresAt                                            time.Time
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
	r.Post("/system/image-updates/check", h.imageUpdateCheck)
	r.Post("/system/image-updates/check-all", h.imageUpdateCheckAll)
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
	var cfg map[string]any
	if httpx.DecodeJSON(r, &cfg) != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	if endpoint, ok := cfg["endpoint"].(string); ok && endpoint != "" {
		if _, e := serviceURL(endpoint, ""); e != nil {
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

func (h *handler) protectUpstreamCredential(tenant, id string, cfg map[string]any) error {
	oldEnvelope, _ := cfg["credentialEnc"].(string)
	delete(cfg, "credentialEnc")
	return protectModelConfig(h.deps.Secret, tenant, id, cfg, oldEnvelope)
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
	_ = json.Unmarshal(u.Config, &cfg)
	return u, cfg, nil
}
func (h *handler) modelAuthStart(w http.ResponseWriter, r *http.Request) {
	if !requireProviderAdmin(w, r) {
		return
	}
	p := principal(r)
	u, cfg, e := h.modelAuthConfig(r.Context(), p.TenantID, chi.URLParam(r, "id"))
	if e != nil {
		statusErr(w, e)
		return
	}
	deviceURL, _ := cfg["deviceAuthorizationUrl"].(string)
	if u.Protocol == "codex" && deviceURL == "" {
		var challenge struct {
			ID       string      `json:"device_auth_id"`
			Code     string      `json:"user_code"`
			Interval json.Number `json:"interval"`
		}
		status, err := h.codexDeviceHTTP(r.Context(), "/api/accounts/deviceauth/usercode", rawJSON(map[string]string{"client_id": codexDeviceClientID}), false, &challenge)
		if err != nil || status != 200 || challenge.ID == "" || challenge.Code == "" {
			httpx.Error(w, 502, "unable to start Codex device login")
			return
		}
		interval, _ := challenge.Interval.Int64()
		if interval < 1 || interval > 60 {
			interval = 5
		}
		h.startModelLogin(w, &modelAuthLogin{updatedAt: u.UpdatedAt, TenantID: p.TenantID, UpstreamID: u.ID, Protocol: "codex", DeviceCode: challenge.ID, UserCode: challenge.Code, VerificationURL: codexDeviceIssuer + "/codex/device", Interval: int(interval)}, codexDeviceTTL)
		return
	}
	clientID, _ := cfg["clientId"].(string)
	if deviceURL == "" || clientID == "" {
		httpx.Error(w, 400, "deviceAuthorizationUrl and clientId required in upstream config")
		return
	}
	form := url.Values{"client_id": []string{clientID}}
	if scope, _ := cfg["scope"].(string); scope != "" {
		form.Set("scope", scope)
	}
	tokenURL, _ := cfg["tokenUrl"].(string)
	if _, err := h.providerURL(tokenURL, ""); err != nil {
		httpx.Error(w, 400, "invalid token endpoint")
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, deviceURL, strings.NewReader(form.Encode()))
	if err != nil {
		httpx.Error(w, 400, "invalid device authorization endpoint")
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
		httpx.Error(w, 502, gwTruncate(strings.Join(strings.Fields(string(raw)), " "), 1000))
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
	h.startModelLogin(w, &modelAuthLogin{updatedAt: u.UpdatedAt, TenantID: p.TenantID, UpstreamID: u.ID, DeviceCode: device.DeviceCode, TokenURL: tokenURL, ClientID: clientID, UserCode: device.UserCode, VerificationURL: verification, Interval: device.Interval}, time.Duration(min(device.ExpiresIn, 86400))*time.Second)
}

func (h *handler) startModelLogin(w http.ResponseWriter, login *modelAuthLogin, ttl time.Duration) {
	id := h.store.id()
	now := h.store.now()
	login.ExpiresAt = now.Add(ttl)
	login.NextPoll = now.Add(time.Duration(login.Interval) * time.Second)
	login.ctx, login.cancel = context.WithTimeout(h.deps.RunContext(), ttl)
	modelAuthLogins.Store(id, login)
	context.AfterFunc(login.ctx, func() { modelAuthLogins.CompareAndDelete(id, login) })
	login.pending(w, id, now)
}

func (login *modelAuthLogin) pending(w http.ResponseWriter, id string, now time.Time) {
	httpx.JSON(w, 200, map[string]any{"loginId": id, "kind": "device", "status": "pending", "userCode": login.UserCode, "verificationUrl": login.VerificationURL, "interval": login.Interval, "expiresIn": int(login.ExpiresAt.Sub(now).Seconds())})
}
func (h *handler) modelAuthPoll(w http.ResponseWriter, r *http.Request) {
	if !requireProviderAdmin(w, r) {
		return
	}
	p := principal(r)
	id := chi.URLParam(r, "id")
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
	login := rawLogin.(*modelAuthLogin)
	if login.TenantID != p.TenantID || login.UpstreamID != id {
		httpx.Error(w, 404, "login not found")
		return
	}
	login.mu.Lock()
	defer login.mu.Unlock()
	current, _ := modelAuthLogins.Load(b.LoginID)
	if current != login || !h.store.now().Before(login.ExpiresAt) {
		modelAuthLogins.Delete(b.LoginID)
		httpx.JSON(w, http.StatusOK, map[string]any{"loginId": b.LoginID, "kind": "device", "status": "error", "error": "login expired"})
		return
	}
	if h.store.now().Before(login.NextPoll) {
		login.pending(w, b.LoginID, h.store.now())
		return
	}
	login.NextPoll = h.store.now().Add(time.Duration(login.Interval) * time.Second)
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	stop := context.AfterFunc(login.ctx, cancel)
	defer stop()
	u, cfg, e := h.modelAuthConfig(ctx, p.TenantID, id)
	if e != nil {
		statusErr(w, e)
		return
	}
	if !u.UpdatedAt.Equal(login.updatedAt) {
		login.cancel()
		httpx.Error(w, 409, "upstream changed; start login again")
		return
	}
	var token map[string]any
	if login.Protocol == "codex" {
		var grant struct {
			Code     string `json:"authorization_code"`
			Verifier string `json:"code_verifier"`
		}
		status, err := h.codexDeviceHTTP(ctx, "/api/accounts/deviceauth/token", rawJSON(map[string]string{"device_auth_id": login.DeviceCode, "user_code": login.UserCode}), false, &grant)
		if status == 403 || status == 404 || status == 429 {
			login.pending(w, b.LoginID, h.store.now())
			return
		}
		if err != nil || status != 200 || grant.Code == "" || grant.Verifier == "" {
			httpx.Error(w, 502, "Codex device authorization failed")
			return
		}
		form := url.Values{"grant_type": {"authorization_code"}, "client_id": {codexDeviceClientID}, "code": {grant.Code}, "code_verifier": {grant.Verifier}, "redirect_uri": {codexDeviceIssuer + "/deviceauth/callback"}}
		status, err = h.codexDeviceHTTP(ctx, "/oauth/token", []byte(form.Encode()), true, &token)
		if err != nil || status != 200 {
			httpx.Error(w, 502, "Codex token exchange failed")
			return
		}
		cfg["baseUrl"] = "https://chatgpt.com"
		setSubscriptionExpiry(cfg, token, h.store.now())
		cfg["clearApiKey"] = true
		delete(cfg, "chatgptAccountId")
		delete(cfg, "chatgptPlan")
		if auth, err := codexAuthClaims(gwStr(token["id_token"])); err == nil {
			cfg["chatgptAccountId"] = gwStr(auth["chatgpt_account_id"])
			cfg["chatgptPlan"] = gwStr(auth["chatgpt_plan_type"])
		}
	} else {
		tokenURL, clientID := login.TokenURL, login.ClientID
		if tokenURL == "" || clientID == "" {
			httpx.Error(w, 400, "token endpoint is not configured")
			return
		}
		form := url.Values{"grant_type": []string{"urn:ietf:params:oauth:grant-type:device_code"}, "device_code": []string{login.DeviceCode}, "client_id": []string{clientID}}
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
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
			errCode := fmt.Sprint(oauthErr["error"])
			if errCode == "authorization_pending" || errCode == "slow_down" {
				if errCode == "slow_down" {
					login.Interval += 5
					login.NextPoll = h.store.now().Add(time.Duration(login.Interval) * time.Second)
				}
				login.pending(w, b.LoginID, h.store.now())
				return
			}
			httpx.JSON(w, http.StatusOK, map[string]any{"loginId": b.LoginID, "kind": "device", "status": "error", "error": errCode})
			return
		}
		if json.Unmarshal(raw, &token) != nil {
			httpx.Error(w, 502, "invalid token response")
			return
		}
	}
	if gwStr(token["access_token"]) == "" {
		httpx.Error(w, 502, "missing access token")
		return
	}
	for _, k := range []string{"access_token", "refresh_token"} {
		if v, ok := token[k]; ok {
			cfg[map[string]string{"access_token": "accessToken", "refresh_token": "refreshToken"}[k]] = v
		}
	}
	if e = h.protectUpstreamCredential(p.TenantID, id, cfg); e != nil {
		statusErr(w, e)
		return
	}
	cfgRaw, _ := json.Marshal(cfg)
	err := h.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&models.ModelUpstream{}).Where("tenant_id=? AND id=? AND config_json=? AND status=? AND updated_at=?", p.TenantID, id, string(u.Config), u.Status, runtimeTimeString(u.UpdatedAt)).Updates(map[string]any{"config_json": string(cfgRaw), "status": "ready", "last_error": nil, "updated_at": runtimeTimeString(h.store.now())})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return ErrConflict
		}
		if u.Protocol == "codex" {
			return tx.Table("upstream_models").Where("tenant_id=? AND upstream_id=? AND capability='image' AND status='ready' AND synced_at IS NOT NULL", p.TenantID, id).Update("status", "unavailable").Error
		}
		return nil
	})
	if err != nil {
		statusErr(w, err)
		return
	}
	modelAuthLogins.Delete(b.LoginID)
	login.cancel()
	reply := map[string]any{"loginId": b.LoginID, "kind": "device", "status": "complete"}
	if u.Protocol == "codex" {
		discoveryCtx, done := context.WithTimeout(r.Context(), 20*time.Second)
		defer done()
		if _, err := h.discoverUpstreamCapability(discoveryCtx, p.TenantID, id, "image"); err != nil {
			reply["modelSyncFailed"] = true
		} else {
			h.invalidateTenantToolCatalogs(discoveryCtx, p.TenantID)
		}
	}
	httpx.JSON(w, http.StatusOK, reply)
}
func (h *handler) modelAuthSubmit(w http.ResponseWriter, r *http.Request) {
	if !requireProviderAdmin(w, r) {
		return
	}
	p := principal(r)
	id := chi.URLParam(r, "id")
	_, cfg, e := h.modelAuthConfig(r.Context(), p.TenantID, id)
	if e != nil {
		statusErr(w, e)
		return
	}
	var b map[string]any
	if httpx.DecodeJSON(r, &b) != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	if encoded, ok := b["credentialsJson"].(string); ok && strings.TrimSpace(encoded) != "" {
		var supplied map[string]any
		if json.Unmarshal([]byte(encoded), &supplied) != nil {
			httpx.Error(w, http.StatusBadRequest, "invalid credentials JSON")
			return
		}
		for key, value := range supplied {
			b[key] = value
		}
		for from, to := range map[string]string{"access_token": "accessToken", "refresh_token": "refreshToken"} {
			if v, ok := supplied[from].(string); ok && v != "" {
				b[to] = v
			}
		}
	}
	if token, ok := b["setupToken"].(string); ok && token != "" {
		b["apiKey"] = token
	}
	if code, ok := b["code"].(string); ok && code != "" {
		b["accessToken"] = code
	}
	for _, k := range []string{"apiKey", "accessToken", "refreshToken", "clientSecret"} {
		if v, ok := b[k]; ok {
			cfg[k] = v
		}
	}
	if e = h.protectUpstreamCredential(p.TenantID, id, cfg); e != nil {
		statusErr(w, e)
		return
	}
	raw, _ := json.Marshal(cfg)
	e = h.deps.Gorm.WithContext(r.Context()).Model(&models.ModelUpstream{}).Where("tenant_id=? AND id=?", p.TenantID, id).Updates(map[string]any{"config_json": string(raw), "status": "ready", "last_error": nil, "updated_at": runtimeTimeString(h.store.now())}).Error
	if e != nil {
		statusErr(w, e)
		return
	}
	loginID, _ := b["loginId"].(string)
	kind := "paste"
	if loginID == "" {
		loginID = h.store.id()
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"loginId": loginID, "kind": kind, "status": "complete"})
}
func (h *handler) modelAuthCancel(w http.ResponseWriter, r *http.Request) {
	if !requireProviderAdmin(w, r) {
		return
	}
	var b struct {
		LoginID string `json:"loginId"`
	}
	_ = json.NewDecoder(r.Body).Decode(&b)
	if v, ok := modelAuthLogins.Load(b.LoginID); ok {
		login := v.(*modelAuthLogin)
		if login.TenantID == principal(r).TenantID && login.UpstreamID == chi.URLParam(r, "id") {
			login.cancel()
			login.mu.Lock()
			modelAuthLogins.CompareAndDelete(b.LoginID, login)
			login.mu.Unlock()
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"loginId": b.LoginID, "kind": "device", "status": "cancelled"})
}
func (h *handler) modelAuthLogout(w http.ResponseWriter, r *http.Request) {
	if !requireProviderAdmin(w, r) {
		return
	}
	p := principal(r)
	id := chi.URLParam(r, "id")
	_, cfg, e := h.modelAuthConfig(r.Context(), p.TenantID, id)
	if e != nil {
		statusErr(w, e)
		return
	}
	delete(cfg, "credentialEnc")
	delete(cfg, "chatgptAccountId")
	delete(cfg, "tokenExpiresAt")
	delete(cfg, "chatgptPlan")
	for _, key := range modelCredentialKeys {
		delete(cfg, key)
		cfg["has"+strings.ToUpper(key[:1])+key[1:]] = false
	}
	raw, _ := json.Marshal(cfg)
	e = h.deps.Gorm.WithContext(r.Context()).Model(&models.ModelUpstream{}).Where("tenant_id=? AND id=?", p.TenantID, id).Updates(map[string]any{"config_json": string(raw), "status": "auth_required", "updated_at": runtimeTimeString(h.store.now())}).Error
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
	ids := []string{}
	if err := h.deps.Gorm.WithContext(ctx).Model(&models.RuntimeNode{}).Where("(tenant_id=? OR is_shared=TRUE) AND status IN ('online','draining')", tenant).Order("name").Pluck("id", &ids).Error; err != nil {
		return map[string]any{"hasUpdates": false, "hasRunningStale": false, "hasErrors": true, "nodes": []any{}}
	}
	nodes := []map[string]any{}
	hasUpdates, hasStale, hasErrors := false, false, false
	for _, id := range ids {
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
		Name     string `gorm:"column:name"`
		Status   string `gorm:"column:status"`
		Kind     string `gorm:"column:kind"`
		IsShared bool   `gorm:"column:is_shared"`
	}
	if err := h.deps.Gorm.WithContext(ctx).Table("runtime_nodes").Select("name,status,kind,is_shared").Where("(tenant_id=? OR is_shared=TRUE) AND id=?", tenant, nodeID).Take(&node).Error; err != nil {
		return nil, err
	}
	name, status, kind, shared := node.Name, node.Status, node.Kind, node.IsShared
	images := []string{}
	if err := h.deps.Gorm.WithContext(ctx).Model(&models.Space{}).Where("tenant_id=? AND runtime_node_id=? AND workspace_image IS NOT NULL", tenant, nodeID).Distinct().Pluck("workspace_image", &images).Error; err != nil {
		return nil, err
	}
	session, err := h.hub.get(nodeID)
	if err != nil {
		return nil, err
	}
	if pull {
		for _, image := range images {
			_ = session.call(ctx, "docker.pull", map[string]any{"image": image}, nil)
		}
	}
	var entries []map[string]any
	if err = session.call(ctx, "docker.images", map[string]any{"images": images}, &entries); err != nil {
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
