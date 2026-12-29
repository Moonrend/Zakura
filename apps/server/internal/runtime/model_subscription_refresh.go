// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"
)

var errSubscriptionRevoked = errors.New("刷新令牌已失效，请重新登录供应商")

func subscriptionAccessExpiry(now time.Time, seconds int64, token string) int64 {
	if seconds > 0 && seconds <= 365*86400 {
		return now.Add(time.Duration(seconds) * time.Second).UnixMilli()
	}
	parts := strings.Split(token, ".")
	if len(parts) == 3 {
		data, err := base64.RawURLEncoding.DecodeString(parts[1])
		var claim struct {
			Exp int64 `json:"exp"`
		}
		if err == nil && json.Unmarshal(data, &claim) == nil && claim.Exp > 0 && claim.Exp < now.AddDate(1, 0, 0).Unix() {
			return claim.Exp * 1000
		}
	}
	return 0
}

func (g *Gateway) storeSubscription(ctx context.Context, tenant string, u Upstream, cfg map[string]any, token subscriptionToken) error {
	token.Access = strings.TrimSpace(token.Access)
	if token.Access == "" || maskedModelCredential(token.Access) || strings.ContainsAny(token.Access, "\r\n\t ") {
		return errors.New("未收到有效的访问令牌")
	}
	now := g.store.now()
	if token.Expiry == 0 {
		seconds, _ := token.ExpiresIn.Int64()
		token.Expiry = subscriptionAccessExpiry(now, seconds, token.Access)
	}
	if token.Expiry > 0 && token.Expiry <= now.UnixMilli() {
		return errors.New("凭据已过期，请重新登录")
	}
	// A replacement account must never inherit the old account's refresh token
	// or an API key that takes precedence over its access token.
	delete(cfg, "oauthExpiresAt")
	if token.Expiry > 0 {
		cfg["oauthExpiresAt"] = token.Expiry
	}
	cfg["accessToken"], cfg["clearApiKey"] = token.Access, true
	if token.Refresh != "" {
		cfg["refreshToken"] = token.Refresh
	} else {
		cfg["clearRefreshToken"] = true
	}
	old, _ := cfg["credentialEnc"].(string)
	if err := protectModelConfig(g.store.deps.Secret, tenant, u.ID, cfg, old); err != nil {
		return err
	}
	status := "ready"
	if u.Status == "disabled" {
		status = u.Status
	}
	result := g.store.deps.Gorm.WithContext(ctx).Table("model_upstreams").Where("tenant_id=? AND id=? AND protocol=? AND config_json=? AND status=?", tenant, u.ID, u.Protocol, string(u.Config), u.Status).Updates(map[string]any{"config_json": string(rawJSON(cfg)), "status": status, "last_error": nil, "updated_at": runtimeTimeString(now)})
	if result.Error != nil {
		return errors.New("无法保存授权凭据")
	}
	if result.RowsAffected != 1 {
		return errors.New("供应商配置或登录状态已改变，请刷新后重试")
	}
	return nil
}

func (g *Gateway) refreshSubscription(ctx context.Context, protocol, refresh string, cfg map[string]any) (subscriptionToken, error) {
	var empty subscriptionToken
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}}
	var endpoint, client string
	switch protocol {
	case "codex":
		endpoint, client = codexDeviceIssuer+"/oauth/token", codexDeviceClientID
	case "grok-build":
		endpoint, client = grokTokenURL, grokClientID
	case "claude-code":
		endpoint, client = claudeTokenURL, claudeClientID
	case "gemini-cli":
		endpoint = geminiTokenURL
		var secret string
		client, secret = geminiOAuthClient()
		if client == "" || secret == "" {
			return empty, errors.New("Gemini 刷新需要配置匹配的 Google OAuth 客户端，请重新导入有效凭据或配置 ZAKURA_GEMINI_CLIENT_ID 和 ZAKURA_GEMINI_CLIENT_SECRET")
		}
		form.Set("client_secret", secret)
	default:
		if protocol == "cursor" {
			return empty, errors.New("Cursor 登录已过期，请重新授权")
		}
		endpoint, _ = cfg["tokenUrl"].(string)
		client, _ = cfg["clientId"].(string)
		if _, err := g.providerURL(endpoint, ""); err != nil || client == "" {
			return empty, errors.New("未配置令牌刷新服务")
		}
	}
	form.Set("client_id", client)
	token, err := g.exchangeSubscription(ctx, endpoint, form, protocol == "claude-code" || protocol == "codex")
	if token.Refresh == "" {
		token.Refresh = refresh
	}
	return token, err
}

func (g *Gateway) authorizedConfig(ctx context.Context, tenant string, u Upstream) (upstreamConfig, error) {
	cfg, err := loadUpstreamConfig(g.store.deps.Secret, tenant, u)
	if err != nil {
		return cfg, err
	}
	if subscriptionKind(u.Protocol) != "" && (cfg.APIKey == "" || u.Status == "auth_required") {
		return cfg, errors.New("订阅尚未登录，请先完成授权")
	}
	if subscriptionKind(u.Protocol) != "" && cfg.AccessToken != "" && !subscriptionBaseAllowed(u.Protocol, cfg.BaseURL) {
		return cfg, errors.New("订阅凭据仅可用于官方服务地址")
	}
	if cfg.AccessToken == "" || cfg.ExpiresAt == 0 || cfg.ExpiresAt > g.store.now().Add(time.Minute).UnixMilli() {
		return cfg, nil
	}
	// Only serialize near-expiry requests. Re-read under the lock because some
	// providers rotate refresh tokens on every redemption.
	hash := sha256.Sum256([]byte(tenant + ":" + u.ID))
	mu := &g.refreshMu[int(hash[0])%len(g.refreshMu)]
	mu.Lock()
	defer mu.Unlock()
	latest, err := g.store.GetUpstream(ctx, tenant, u.ID)
	if err != nil {
		return cfg, err
	}
	if latest.Protocol != u.Protocol || latest.Status != "ready" {
		return cfg, errors.New("供应商授权已变更")
	}
	cfg, err = loadUpstreamConfig(g.store.deps.Secret, tenant, latest)
	if err != nil {
		return cfg, err
	}
	if subscriptionKind(u.Protocol) != "" && !subscriptionBaseAllowed(u.Protocol, cfg.BaseURL) {
		return cfg, errors.New("订阅凭据仅可用于官方服务地址")
	}
	if cfg.AccessToken == "" {
		return cfg, errors.New("请重新登录供应商")
	}
	if cfg.ExpiresAt == 0 || cfg.ExpiresAt > g.store.now().Add(time.Minute).UnixMilli() {
		return cfg, nil
	}
	if cfg.RefreshToken == "" {
		if cfg.ExpiresAt > g.store.now().UnixMilli() {
			return cfg, nil
		}
		return cfg, errors.New("授权已过期，请重新登录")
	}
	var fields map[string]any
	if json.Unmarshal(latest.Config, &fields) != nil {
		return cfg, errors.New("供应商配置无效")
	}
	token, err := g.refreshSubscription(ctx, u.Protocol, cfg.RefreshToken, fields)
	if err != nil {
		if errors.Is(err, errSubscriptionRevoked) && subscriptionKind(u.Protocol) != "" {
			// A concurrent replacement must keep its credentials and ready status.
			result := g.store.deps.Gorm.WithContext(ctx).Table("model_upstreams").Where("tenant_id=? AND id=? AND protocol=? AND config_json=? AND status='ready'", tenant, latest.ID, latest.Protocol, string(latest.Config)).Updates(map[string]any{"status": "auth_required", "updated_at": runtimeTimeString(g.store.now())})
			if result.Error != nil {
				return cfg, errors.New("无法更新订阅登录状态")
			}
			return cfg, err
		}
		if cfg.ExpiresAt > g.store.now().UnixMilli() {
			return cfg, nil
		}
		return cfg, err
	}
	if err = g.storeSubscription(ctx, tenant, latest, fields, token); err != nil {
		return cfg, err
	}
	latest.Config = raw(fields)
	return loadUpstreamConfig(g.store.deps.Secret, tenant, latest)
}
