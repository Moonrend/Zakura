// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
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
)

// Upstream OAuth token refresh (OAuth 2.1 §4.3 with RFC 8707 resource).

// mcpTokenRefreshSkew refreshes slightly before expiry so a call does not race
// the token's last second.
const mcpTokenRefreshSkew = 60 * time.Second

// errMCPTokenExpired is returned before any request when the stored access
// token is known to be expired and a refresh token exists.
var errMCPTokenExpired = errors.New("MCP access token expired")

// mcpHTTPStatusError is a non-2xx upstream response.
type mcpHTTPStatusError struct {
	Status int
	Detail string
}

func (e *mcpHTTPStatusError) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("MCP status %d: %s", e.Status, e.Detail)
	}
	return fmt.Sprintf("MCP status %d", e.Status)
}

// mcpOAuthSecret is the refresh-relevant part of an instance's decrypted secret.
type mcpOAuthSecret struct {
	RefreshToken  string `json:"refresh_token"`
	ExpiresAt     int64  `json:"expires_at"`
	TokenEndpoint string `json:"oauthTokenEndpoint"`
	ClientID      string `json:"oauthClientId"`
	ClientSecret  string `json:"oauthClientSecret"`
	Resource      string `json:"oauthResource"`
	RefreshedAt   int64  `json:"oauthRefreshedAt"`
	// Older connections kept the client secret under these keys.
	LegacyClientSecret string `json:"clientSecret"`
}

func (s mcpOAuthSecret) managed() bool { return s.RefreshToken != "" || s.TokenEndpoint != "" }

func (s mcpOAuthSecret) expired(now time.Time) bool {
	return s.RefreshToken != "" && s.ExpiresAt > 0 && now.Add(mcpTokenRefreshSkew).Unix() >= s.ExpiresAt
}

// One refresh per instance at a time: refresh tokens may rotate, so a second
// concurrent refresh with the old token would fail.
var mcpRefreshLocks sync.Map // instance id -> *sync.Mutex

func (h *handler) mcpDecryptSecret(inst mcpInstance) (map[string]any, error) {
	var env struct {
		Enc string `json:"enc"`
	}
	_ = json.Unmarshal(inst.Secret, &env)
	out := map[string]any{}
	if env.Enc == "" {
		_ = json.Unmarshal(inst.Secret, &out)
		return out, nil
	}
	plain, err := openSecretBox(h.deps.Secret, "mcp:"+inst.ID, env.Enc)
	if err != nil {
		return nil, errors.New("MCP credentials could not be decrypted")
	}
	if json.Unmarshal(plain, &out) != nil {
		return nil, errors.New("invalid MCP credential payload")
	}
	return out, nil
}

func mcpOAuthSecretOf(secret map[string]any) mcpOAuthSecret {
	raw, _ := json.Marshal(secret)
	var out mcpOAuthSecret
	_ = json.Unmarshal(raw, &out)
	return out
}

// refreshMCPUpstreamToken exchanges the stored refresh token and persists the
// new tokens. since is when the failing call started: if another call
// refreshed after that, its result is reused instead of refreshing again.
// managed=false means the instance has no OAuth connection (an API key or a
// probe), so the caller keeps its original error.
func (h *handler) refreshMCPUpstreamToken(ctx context.Context, inst mcpInstance, since time.Time) (mcpInstance, bool, error) {
	if inst.TenantID == "" || inst.ID == "" {
		return inst, false, nil
	}
	if initial, err := h.mcpDecryptSecret(inst); err != nil || !mcpOAuthSecretOf(initial).managed() {
		return inst, false, nil
	}
	value, _ := mcpRefreshLocks.LoadOrStore(inst.ID, &sync.Mutex{})
	lock := value.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()
	current, err := h.getMCPInstance(ctx, inst.TenantID, inst.ID)
	if err != nil {
		return inst, true, err
	}
	secret, err := h.mcpDecryptSecret(current)
	if err != nil {
		return inst, true, err
	}
	oauth := mcpOAuthSecretOf(secret)
	if oauth.RefreshedAt > since.UnixMilli() && !oauth.expired(time.Now()) {
		return current, true, nil
	}
	if oauth.RefreshToken == "" {
		return inst, true, h.mcpAuthRequired(ctx, current, "the MCP server rejected the credential and no refresh token is stored; reconnect the server")
	}
	tokenEndpoint, clientID := oauth.TokenEndpoint, oauth.ClientID
	if tokenEndpoint == "" || clientID == "" {
		var cfg struct {
			TokenEndpoint string `json:"oauthTokenEndpoint"`
			ClientID      string `json:"oauthClientId"`
		}
		_ = json.Unmarshal(current.Config, &cfg)
		if tokenEndpoint == "" {
			tokenEndpoint = cfg.TokenEndpoint
		}
		if clientID == "" {
			clientID = cfg.ClientID
		}
	}
	if tokenEndpoint == "" || clientID == "" {
		return inst, true, h.mcpAuthRequired(ctx, current, "the stored OAuth connection cannot be refreshed; reconnect the server")
	}
	safe, err := h.providerURL(tokenEndpoint, "")
	if err != nil {
		return inst, true, h.mcpAuthRequired(ctx, current, "invalid token endpoint")
	}
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {oauth.RefreshToken}, "client_id": {clientID}}
	if oauth.Resource != "" {
		form.Set("resource", oauth.Resource)
	}
	clientSecret := oauth.ClientSecret
	if clientSecret == "" {
		clientSecret = oauth.LegacyClientSecret
	}
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}
	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, safe.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return inst, true, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := h.egressHTTPClient().Do(req)
	if err != nil {
		return inst, true, err
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	var token struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
		Scope        string `json:"scope"`
	}
	if resp.StatusCode/100 != 2 || json.Unmarshal(raw, &token) != nil || strings.TrimSpace(token.AccessToken) == "" {
		if resp.StatusCode >= 500 {
			return inst, true, fmt.Errorf("OAuth token refresh failed: status %d", resp.StatusCode)
		}
		return inst, true, h.mcpAuthRequired(ctx, current, "refreshing the OAuth token failed: "+boundedMCPErrorDetail(raw))
	}
	now := time.Now()
	secret["access_token"] = token.AccessToken
	secret["token"] = token.AccessToken
	if token.RefreshToken != "" {
		secret["refresh_token"] = token.RefreshToken
	}
	if token.ExpiresIn > 0 {
		secret["expires_at"] = now.Unix() + token.ExpiresIn
		secret["expires_in"] = token.ExpiresIn
	} else {
		delete(secret, "expires_at")
	}
	if token.Scope != "" {
		secret["scope"] = token.Scope
	}
	secret["oauthRefreshedAt"] = now.UnixMilli()
	merged, _ := json.Marshal(secret)
	enc, err := secretBox(h.deps.Secret, "mcp:"+current.ID, merged)
	if err != nil {
		return inst, true, err
	}
	stored, _ := json.Marshal(map[string]any{"enc": enc, "hasToken": true})
	if err := h.deps.Gorm.WithContext(context.WithoutCancel(ctx)).Model(&models.ComponentInstance{}).Where("tenant_id=? AND id=?", current.TenantID, current.ID).Updates(map[string]any{"secret_json": string(stored), "last_error": nil, "updated_at": runtimeTimeString(h.store.now())}).Error; err != nil {
		return inst, true, err
	}
	rekeyMCPToolsSecret(h, current.ID, current.Secret, stored)
	current.Secret = stored
	return current, true, nil
}

// mcpAuthRequired records the failure on the instance so the MCP pages offer
// to reconnect, and returns the coded error.
func (h *handler) mcpAuthRequired(ctx context.Context, inst mcpInstance, message string) error {
	err := mcpCoded(mcpCodeAuthRequired, message)
	if inst.TenantID != "" && inst.ID != "" {
		_ = h.deps.Gorm.WithContext(context.WithoutCancel(ctx)).Model(&models.ComponentInstance{}).Where("tenant_id=? AND id=?", inst.TenantID, inst.ID).Updates(map[string]any{"last_error": gwTruncate(err.Error(), 500), "updated_at": runtimeTimeString(h.store.now())}).Error
	}
	return err
}
