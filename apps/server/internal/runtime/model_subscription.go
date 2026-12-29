// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

const (
	grokDeviceURL  = "https://auth.x.ai/oauth2/device/code"
	grokTokenURL   = "https://auth.x.ai/oauth2/token"
	grokClientID   = "b1a00492-073a-47ea-816f-4c329264a828"
	claudeClientID = "9d1c250a-e61b-44d9-88ed-5944d1962f5e"
	claudeCallback = "https://platform.claude.com/oauth/code/callback"
	claudeTokenURL = "https://platform.claude.com/v1/oauth/token"
	geminiCallback = "https://codeassist.google.com/authcode"
	geminiTokenURL = "https://oauth2.googleapis.com/token"
)

// The installed-app client distributed with Gemini CLI (code_assist/oauth2.js).
// An installation using a custom client must supply both matching values.
func geminiOAuthClient() (string, string) {
	id, key := os.Getenv("ZAKURA_GEMINI_CLIENT_ID"), os.Getenv("ZAKURA_GEMINI_CLIENT_SECRET")
	if id != "" || key != "" {
		return id, key
	}
	return "681255809395-oo8ft2oprdrnp9e3aqf6av3hmdib135j.apps.googleusercontent.com", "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"
}

var subscriptionBases = map[string]string{
	"codex":       "https://chatgpt.com",
	"grok-build":  "https://cli-chat-proxy.grok.com/v1",
	"claude-code": "https://api.anthropic.com",
	"cursor":      "https://cursor.com",
	"gemini-cli":  "https://cloudcode-pa.googleapis.com",
}

func subscriptionBaseAllowed(protocol, base string) bool {
	return base == "" || strings.TrimRight(base, "/") == subscriptionBases[protocol]
}

type subscriptionStatus struct {
	LoggedIn  bool   `json:"loggedIn"`
	LoginKind string `json:"loginKind"`
	ExpiresAt int64  `json:"expiresAt,omitempty"`
}

func subscriptionKind(protocol string) string {
	switch protocol {
	case "codex", "grok-build":
		return "device"
	case "claude-code", "gemini-cli":
		return "pkce"
	case "cursor":
		return "sdk"
	}
	return ""
}

func validSubscriptionURL(raw, protocol string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return false
	}
	switch protocol {
	case "grok-build":
		return u.Host == "accounts.x.ai" || u.Host == "auth.x.ai" || u.Host == "accounts.grok.com"
	case "cursor":
		return u.Host == "cursor.com" || u.Host == "www.cursor.com"
	}
	return true
}

type subscriptionFlow struct {
	ctx      context.Context
	cancel   context.CancelFunc
	busy     sync.Mutex
	interval int
	cursor   <-chan subscriptionToken
}

func subscriptionActor(r *http.Request) string {
	p := principal(r)
	if p.APIKey {
		return "key:" + p.APIKeyID
	}
	return "user:" + p.UserID
}

func (login modelAuthLogin) matches(r *http.Request, u Upstream) bool {
	return login.Flow != nil && login.TenantID == principal(r).TenantID && login.UpstreamID == u.ID && login.Actor == subscriptionActor(r) && login.Protocol == u.Protocol && login.ConfigDigest == acpLoginDigest(u.Config)
}

func (login modelAuthLogin) close(id string) {
	if modelAuthLogins.CompareAndDelete(id, login) && login.Flow != nil {
		login.Flow.cancel()
	}
}

func (h *handler) registerModelLogin(r *http.Request, u Upstream, login modelAuthLogin, seconds int) string {
	id := h.store.id()
	login.TenantID, login.UpstreamID, login.Actor, login.Protocol, login.ConfigDigest = principal(r).TenantID, u.ID, subscriptionActor(r), u.Protocol, acpLoginDigest(u.Config)
	ttl := time.Duration(seconds) * time.Second
	login.ExpiresAt = h.store.now().Add(ttl)
	if login.Flow == nil {
		login.Flow = &subscriptionFlow{interval: 5}
	}
	if login.Flow.ctx == nil {
		login.Flow.ctx, login.Flow.cancel = context.WithCancel(h.deps.RunContext())
	}
	modelAuthLogins.Store(id, login)
	timer := time.AfterFunc(ttl, func() { login.close(id) })
	context.AfterFunc(login.Flow.ctx, func() { timer.Stop(); modelAuthLogins.CompareAndDelete(id, login) })
	return id
}

func (h *handler) startSubscription(w http.ResponseWriter, r *http.Request, u Upstream) {
	login := modelAuthLogin{Kind: subscriptionKind(u.Protocol)}
	out := map[string]any{"kind": login.Kind, "status": "pending", "expiresIn": 900, "interval": 5}
	switch u.Protocol {
	case "codex":
		var code struct {
			ID       string      `json:"device_auth_id"`
			User     string      `json:"user_code"`
			Legacy   string      `json:"usercode"`
			Interval json.Number `json:"interval"`
		}
		status, err := h.codexDeviceHTTP(r.Context(), "/api/accounts/deviceauth/usercode", rawJSON(map[string]string{"client_id": codexDeviceClientID}), false, &code)
		if errors.Is(err, errCodexServerRegion) {
			h.codexDeviceError(w, err)
			return
		}
		login.DeviceCode, login.UserCode = code.ID, firstNonEmpty(code.User, code.Legacy)
		if err != nil || status != 200 || login.DeviceCode == "" || login.UserCode == "" {
			httpx.Error(w, 502, "无法申请 Codex 设备码")
			return
		}
		if seconds, _ := code.Interval.Int64(); seconds > 0 && seconds <= 60 {
			out["interval"] = seconds
		}
		out["userCode"], out["verificationUrl"] = login.UserCode, codexDeviceIssuer+"/codex/device"
	case "claude-code", "gemini-cli":
		var entropy [64]byte
		rand.Read(entropy[:])
		login.Verifier = base64.RawURLEncoding.EncodeToString(entropy[:32])
		login.State = base64.RawURLEncoding.EncodeToString(entropy[32:])
		challenge := sha256.Sum256([]byte(login.Verifier))
		query := url.Values{"client_id": {claudeClientID}, "redirect_uri": {claudeCallback}, "code": {"true"}, "response_type": {"code"}, "scope": {"user:inference"}, "state": {login.State}, "code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])}}
		out["verificationUrl"] = "https://claude.com/cai/oauth/authorize?" + query.Encode()
		if u.Protocol == "gemini-cli" {
			client, key := geminiOAuthClient()
			if client == "" || key == "" {
				httpx.Error(w, 400, "Google OAuth 客户端配置不完整")
				return
			}
			query.Del("code")
			query.Set("client_id", client)
			query.Set("redirect_uri", geminiCallback)
			query.Set("scope", "https://www.googleapis.com/auth/cloud-platform https://www.googleapis.com/auth/userinfo.email https://www.googleapis.com/auth/userinfo.profile")
			query.Set("access_type", "offline")
			out["verificationUrl"] = "https://accounts.google.com/o/oauth2/v2/auth?" + query.Encode()
		}
	case "cursor":
		link, flow, err := h.startCursorLogin(r.Context())
		if err != nil {
			httpx.Error(w, 502, err.Error())
			return
		}
		login.Flow = flow
		out["verificationUrl"] = link
	}
	if n, ok := out["interval"].(int64); ok {
		login.Flow = &subscriptionFlow{interval: int(n)}
	}
	out["loginId"] = h.registerModelLogin(r, u, login, 900)
	httpx.JSON(w, 200, out)
}

type subscriptionToken struct {
	Access    string      `json:"access_token"`
	Refresh   string      `json:"refresh_token"`
	ExpiresIn json.Number `json:"expires_in"`
	Expiry    int64       `json:"-"`
}

func (h *handler) pollSubscription(w http.ResponseWriter, r *http.Request, u Upstream, cfg map[string]any, id string, login modelAuthLogin) {
	var token subscriptionToken
	pending := func() {
		httpx.JSON(w, 200, map[string]any{"loginId": id, "kind": login.Kind, "status": "pending", "interval": login.Flow.interval})
	}
	failed := func(err error) {
		login.close(id)
		message := "授权已失效或被拒绝，请重新登录。"
		if errors.Is(err, errCodexServerRegion) {
			message = "OpenAI 不支持服务器所在地区的授权。"
		}
		httpx.JSON(w, 200, map[string]any{"loginId": id, "kind": login.Kind, "status": "error", "error": message})
	}
	if u.Protocol == "cursor" {
		select {
		case token = <-login.Flow.cursor:
			if token.Access == "" {
				failed(nil)
				return
			}
		default:
			pending()
			return
		}
	} else {
		var grant struct {
			Code     string `json:"authorization_code"`
			Verifier string `json:"code_verifier"`
		}
		status, err := h.codexDeviceHTTP(r.Context(), "/api/accounts/deviceauth/token", rawJSON(map[string]string{"device_auth_id": login.DeviceCode, "user_code": login.UserCode}), false, &grant)
		if err == nil && (status == 403 || status == 404) {
			pending()
			return
		}
		if err != nil || status != 200 || grant.Code == "" || grant.Verifier == "" {
			failed(err)
			return
		}
		form := url.Values{"grant_type": {"authorization_code"}, "client_id": {codexDeviceClientID}, "code": {grant.Code}, "code_verifier": {grant.Verifier}, "redirect_uri": {codexDeviceIssuer + "/deviceauth/callback"}}
		status, err = h.codexDeviceHTTP(r.Context(), "/oauth/token", []byte(form.Encode()), true, &token)
		if err != nil || status != 200 || token.Access == "" {
			failed(err)
			return
		}
	}
	h.finishSubscription(w, r, u, cfg, id, login, token)
}

func (g *Gateway) exchangeSubscription(ctx context.Context, endpoint string, fields url.Values, asJSON bool) (subscriptionToken, error) {
	var token subscriptionToken
	body, ctype := []byte(fields.Encode()), "application/x-www-form-urlencoded"
	if asJSON {
		m := map[string]string{}
		for key := range fields {
			m[key] = fields.Get(key)
		}
		body = rawJSON(m)
		ctype = "application/json"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return token, err
	}
	req.Header.Set("Content-Type", ctype)
	client := *g.providerHTTPClient()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return token, errors.New("无法连接授权服务")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden && endpoint == claudeTokenURL {
		return token, errors.New("Anthropic 拒绝了来自当前服务器的授权请求（HTTP 403），请检查服务地区和账号权限")
	}
	if resp.StatusCode == http.StatusForbidden && endpoint == codexDeviceIssuer+"/oauth/token" {
		return token, errors.New("OpenAI 拒绝了来自当前服务器的令牌请求（HTTP 403），请检查服务地区和账号权限")
	}
	if fields.Get("grant_type") == "refresh_token" && (resp.StatusCode == 400 || resp.StatusCode == 401) {
		var failure struct {
			Error string `json:"error"`
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&failure) == nil && failure.Error == "invalid_grant" {
			return token, errSubscriptionRevoked
		}
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&token) != nil || token.Access == "" {
		return token, fmt.Errorf("授权服务未返回有效令牌（HTTP %d），请重新授权", resp.StatusCode)
	}
	return token, nil
}

func subscriptionExpiry(cfg map[string]any) int64 {
	for _, key := range []string{"oauthExpiresAt", "expiry_date", "expiryDate", "expires_at", "expiry"} {
		if v, ok := cfg[key]; ok {
			s := fmt.Sprint(v)
			if t, err := time.Parse(time.RFC3339, s); err == nil {
				return t.UnixMilli()
			}
			if n, err := strconv.ParseFloat(s, 64); err == nil && n > 0 {
				if n < 1e10 {
					n *= 1000
				}
				return int64(n)
			}
		}
	}
	return 0
}

func parseSubscriptionToken(fields map[string]any) subscriptionToken {
	for _, k := range []string{"tokens", "credentials"} {
		if sub, ok := fields[k].(map[string]any); ok {
			fields = sub
			break
		}
	}
	get := func(keys ...string) string {
		for _, k := range keys {
			if s, ok := fields[k].(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
		return ""
	}
	return subscriptionToken{Access: get("access_token", "accessToken"), Refresh: get("refresh_token", "refreshToken"), Expiry: subscriptionExpiry(fields)}
}

func (h *handler) submitSubscription(w http.ResponseWriter, r *http.Request, u Upstream, cfg, b map[string]any) {
	if subscriptionKind(u.Protocol) != "" && !subscriptionBaseAllowed(u.Protocol, gwStr(cfg["baseUrl"])) {
		httpx.Error(w, 400, "订阅授权仅支持官方服务地址")
		return
	}
	id, _ := b["loginId"].(string)
	code, _ := b["code"].(string)
	setup, _ := b["setupToken"].(string)
	encoded, _ := b["credentialsJson"].(string)
	login := modelAuthLogin{Kind: "paste"}
	if id != "" {
		value, ok := modelAuthLogins.Load(id)
		if !ok {
			httpx.Error(w, 404, "登录已过期")
			return
		}
		login = value.(modelAuthLogin)
		if !login.matches(r, u) || !h.store.now().Before(login.ExpiresAt) || (login.Kind != "pkce" && login.Kind != "paste") {
			httpx.Error(w, 409, "登录配置已改变，请重新登录")
			return
		}
		if !login.Flow.busy.TryLock() {
			httpx.Error(w, 409, "正在确认授权")
			return
		}
		defer login.Flow.busy.Unlock()
	}
	var token subscriptionToken
	switch {
	case code != "" && login.Kind == "pkce" && u.Protocol == "gemini-cli":
		code = strings.TrimSpace(code)
		if cb, err := url.Parse(code); err == nil && cb.IsAbs() {
			if cb.Scheme+"://"+cb.Host+cb.Path != geminiCallback || cb.User != nil || cb.Query().Get("state") != login.State {
				httpx.Error(w, 400, "Google 回调地址或登录状态不匹配")
				return
			}
			code = cb.Query().Get("code")
		}
		if code == "" {
			httpx.Error(w, 400, "请粘贴 Google 返回的授权码")
			return
		}
		client, key := geminiOAuthClient()
		fields := url.Values{"grant_type": {"authorization_code"}, "client_id": {client}, "client_secret": {key}, "redirect_uri": {geminiCallback}, "code": {code}, "code_verifier": {login.Verifier}}
		var err error
		token, err = h.service.gateway.exchangeSubscription(r.Context(), geminiTokenURL, fields, false)
		if err != nil {
			httpx.Error(w, 502, err.Error())
			return
		}
	case code != "":
		if login.Kind != "pkce" || u.Protocol != "claude-code" {
			httpx.Error(w, 400, "请先开始 Claude 登录")
			return
		}
		code = strings.TrimSpace(code)
		var state string
		if cb, err := url.Parse(code); err == nil && cb.IsAbs() {
			if cb.Scheme+"://"+cb.Host+cb.Path != claudeCallback || cb.User != nil {
				httpx.Error(w, 400, "回调地址不匹配")
				return
			}
			code, state = cb.Query().Get("code"), cb.Query().Get("state")
		} else {
			code, state, _ = strings.Cut(code, "#")
		}
		if state != login.State || code == "" {
			httpx.Error(w, 400, "请粘贴本次登录的完整 code#state 或回调地址")
			return
		}
		fields := url.Values{"grant_type": {"authorization_code"}, "client_id": {claudeClientID}, "redirect_uri": {claudeCallback}, "code": {code}, "state": {state}, "code_verifier": {login.Verifier}}
		var err error
		token, err = h.service.gateway.exchangeSubscription(r.Context(), claudeTokenURL, fields, true)
		if err != nil {
			httpx.Error(w, 502, err.Error())
			return
		}
	case setup != "" && u.Protocol == "claude-code" && id == "":
		token.Access = strings.TrimSpace(setup)
		if !strings.HasPrefix(token.Access, "sk-ant-oat") {
			httpx.Error(w, 400, "请粘贴 claude setup-token 返回的订阅令牌")
			return
		}
	case encoded != "" && login.Kind == "paste" && (u.Protocol == "gemini-cli" || u.Protocol == "codex" || subscriptionKind(u.Protocol) == ""):
		var fields map[string]any
		if json.Unmarshal([]byte(encoded), &fields) != nil {
			httpx.Error(w, 400, "凭据 JSON 格式不正确")
			return
		}
		token = parseSubscriptionToken(fields)
		if subscriptionKind(u.Protocol) == "" && token.Access == "" {
			token.Access = gwStr(fields["apiKey"])
		}
		if subscriptionKind(u.Protocol) != "" && (fields["apiKey"] != nil || token.Access == "" && token.Refresh == "") {
			httpx.Error(w, 400, "请导入 OAuth 账号凭据")
			return
		}
	case subscriptionKind(u.Protocol) == "":
		token = parseSubscriptionToken(b)
		if token.Access == "" {
			token.Access = gwStr(b["apiKey"])
		}
	default:
		httpx.Error(w, 400, "请选择此供应商支持的授权方式")
		return
	}
	if token.Expiry == 0 {
		seconds, _ := token.ExpiresIn.Int64()
		token.Expiry = subscriptionAccessExpiry(h.store.now(), seconds, token.Access)
	}
	if token.Refresh != "" && (token.Access == "" || token.Expiry > 0 && token.Expiry <= h.store.now().UnixMilli()) {
		next, err := h.service.gateway.refreshSubscription(r.Context(), u.Protocol, token.Refresh, cfg)
		if err != nil {
			httpx.Error(w, 400, err.Error())
			return
		}
		token = next
	}
	if id == "" && subscriptionKind(u.Protocol) != "" {
		if token.Access == "" || maskedModelCredential(token.Access) || strings.ContainsAny(token.Access, "\r\n\t ") {
			httpx.Error(w, 400, "未收到有效的访问令牌")
			return
		}
		// Check imported credentials against the official endpoint before replacing a working account.
		probe := Upstream{Protocol: u.Protocol, Config: raw(map[string]string{"accessToken": token.Access})}
		if _, err := h.fetchUpstreamModelList(r.Context(), principal(r).TenantID, probe); err != nil {
			httpx.Error(w, 400, "无法验证订阅凭据，请检查凭据、账号权限及服务地区")
			return
		}
	}
	h.finishSubscription(w, r, u, cfg, id, login, token)
}

func (h *handler) finishSubscription(w http.ResponseWriter, r *http.Request, u Upstream, cfg map[string]any, id string, login modelAuthLogin, token subscriptionToken) {
	if login.Flow != nil {
		if !h.store.now().Before(login.ExpiresAt) || !modelAuthLogins.CompareAndDelete(id, login) {
			httpx.Error(w, 409, "本次登录已取消或过期")
			return
		}
		defer login.Flow.cancel()
	} else {
		id = h.store.id()
	}
	if err := h.service.gateway.storeSubscription(r.Context(), principal(r).TenantID, u, cfg, token); err != nil {
		httpx.Error(w, 400, err.Error())
		return
	}
	httpx.JSON(w, 200, map[string]any{"loginId": id, "kind": login.Kind, "status": "complete"})
}
