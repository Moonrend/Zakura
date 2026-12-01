// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"time"
)

func setSubscriptionExpiry(config, token map[string]any, now time.Time) {
	delete(config, "tokenExpiresAt")
	if seconds := gwInt(token["expires_in"]); seconds > 0 {
		config["tokenExpiresAt"] = now.Unix() + int64(seconds)
	}
}

func (g *Gateway) upstreamCredentials(ctx context.Context, tenant string, u Upstream) (upstreamConfig, error) {
	cfg, err := loadUpstreamConfig(g.store.deps.Secret, tenant, u)
	if err != nil || u.Protocol != "codex" || cfg.BaseURL != "https://chatgpt.com" || cfg.RefreshToken == "" || cfg.TokenExpiresAt == 0 || cfg.TokenExpiresAt > g.store.now().Add(time.Minute).Unix() {
		return cfg, err
	}
	result := g.subscriptionRefresh.DoChan(tenant+"/"+u.ID, func() (any, error) {
		refreshCtx, cancel := context.WithTimeout(g.store.deps.RunContext(), 20*time.Second)
		defer cancel()
		current, err := g.store.GetUpstream(refreshCtx, tenant, u.ID)
		if err != nil {
			return nil, err
		}
		if current.Status != "ready" {
			return nil, ErrNotFound
		}
		if string(current.Config) != string(u.Config) {
			return loadUpstreamConfig(g.store.deps.Secret, tenant, current)
		}
		h := handler{deps: g.store.deps}
		form := url.Values{"grant_type": {"refresh_token"}, "client_id": {codexDeviceClientID}, "refresh_token": {cfg.RefreshToken}}
		var token map[string]any
		status, err := h.codexDeviceHTTP(refreshCtx, "/oauth/token", []byte(form.Encode()), true, &token)
		if err != nil || status != 200 || gwStr(token["access_token"]) == "" {
			return nil, errors.New("Codex subscription token refresh failed")
		}
		var config map[string]any
		if err := json.Unmarshal(current.Config, &config); err != nil {
			return nil, err
		}
		config["accessToken"] = token["access_token"]
		if refresh := gwStr(token["refresh_token"]); refresh != "" {
			config["refreshToken"] = refresh
		}
		setSubscriptionExpiry(config, token, g.store.now())
		if err := h.protectUpstreamCredential(tenant, u.ID, config); err != nil {
			return nil, err
		}
		encoded := rawJSON(config)
		res := g.store.deps.Gorm.WithContext(refreshCtx).Table("model_upstreams").Where("tenant_id=? AND id=? AND status='ready' AND config_json=?", tenant, u.ID, string(current.Config)).Updates(map[string]any{"config_json": string(encoded), "updated_at": runtimeTimeString(g.store.now())})
		if res.Error != nil {
			return nil, res.Error
		}
		if res.RowsAffected != 1 {
			return nil, ErrConflict
		}
		current.Config = encoded
		return loadUpstreamConfig(g.store.deps.Secret, tenant, current)
	})
	select {
	case <-ctx.Done():
		return upstreamConfig{}, ctx.Err()
	case r := <-result:
		if r.Err != nil {
			return upstreamConfig{}, r.Err
		}
		return r.Val.(upstreamConfig), nil
	}
}
