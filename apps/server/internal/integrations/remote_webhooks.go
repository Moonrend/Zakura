// SPDX-License-Identifier: AGPL-3.0-or-later
package integrations

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	internalruntime "github.com/Moonrend/Zakura/apps/server/internal/runtime"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const telegramAPIBase = "https://api.telegram.org"
const webexDefaultAPIBase = "https://webexapis.com/v1"

func isAutoWebhookPlatform(platform string) bool {
	return platform == "telegram" || platform == "webex"
}

func strVal(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case json.Number:
		return t.String()
	default:
		return ""
	}
}

func randomWebhookToken(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func preserveChannelStatusMeta(existingSettingsJSON string, incoming any) map[string]any {
	next := map[string]any{}
	if m, ok := incoming.(map[string]any); ok && m != nil {
		for k, v := range m {
			next[k] = v
		}
	}
	var old map[string]any
	if json.Unmarshal([]byte(existingSettingsJSON), &old) == nil && old != nil {
		for _, k := range []string{"webhookStatus", "webhookError", "webhookSyncedAt", "botUsername", "botName", "__webexWebhookId"} {
			if _, exists := next[k]; !exists {
				if v, ok := old[k]; ok {
					next[k] = v
				}
			}
		}
	}
	return next
}

func (h *handler) decryptChannelConfig(tenant string, row remoteChannelRow) map[string]any {
	if row.ConfigEnc == "" {
		return map[string]any{}
	}
	raw, err := decrypt(h.deps.Secret, tenant+":"+row.ID, row.ConfigEnc)
	if err != nil {
		return map[string]any{}
	}
	var cfg map[string]any
	if json.Unmarshal(raw, &cfg) != nil || cfg == nil {
		return map[string]any{}
	}
	return cfg
}

// prepareChannelCredentials merges incoming credentials over existing credentials
// (preserving untouched secret fields), rejects deprecated polling modes, and
// auto-generates missing webhook verification/signing tokens where supported.
func prepareChannelCredentials(platform string, existingCfg, incomingCfg map[string]any, mergeExisting bool) (map[string]any, map[string]string, error) {
	merged := map[string]any{}
	autoSet := map[string]bool{}
	if mergeExisting && existingCfg != nil {
		for k, v := range existingCfg {
			merged[k] = v
		}
		for _, v := range asAnySlice(existingCfg["__autoFields"]) {
			if s, ok := v.(string); ok && s != "" {
				autoSet[s] = true
			}
		}
	}

	for k, v := range incomingCfg {
		if strings.HasPrefix(k, "__") {
			continue
		}
		s, isStr := v.(string)
		if isStr {
			s = strings.TrimSpace(s)
			if s == "" && mergeExisting {
				// Blank input in edit sheet preserves existing saved secret.
				continue
			}
			merged[k] = s
			if s != "" {
				delete(autoSet, k)
			}
			continue
		}
		if v == nil && mergeExisting {
			continue
		}
		merged[k] = v
		delete(autoSet, k)
	}

	if platform == "telegram" {
		if mode := strings.ToLower(strings.TrimSpace(strVal(incomingCfg["mode"]))); mode == "polling" {
			return nil, nil, errors.New("Telegram 仅支持 Webhook 模式，已移除轮询模式")
		}
		delete(merged, "mode")
	}

	generated := map[string]string{}
	addAuto := func(key string, expose bool) {
		if strings.TrimSpace(strVal(merged[key])) != "" {
			return
		}
		tok := randomWebhookToken(32)
		merged[key] = tok
		autoSet[key] = true
		if expose {
			generated[key] = tok
		}
	}

	switch platform {
	case "telegram":
		if strings.TrimSpace(strVal(merged["botToken"])) != "" {
			addAuto("secretToken", false)
		}
	case "webex":
		if strings.TrimSpace(strVal(merged["botToken"])) != "" {
			addAuto("webhookSecret", false)
		}
	case "whatsapp":
		if strings.TrimSpace(strVal(merged["accessToken"])) != "" {
			addAuto("verifyToken", true)
		}
	case "messenger":
		if strings.TrimSpace(strVal(merged["pageAccessToken"])) != "" {
			addAuto("verifyToken", true)
		}
	case "github":
		if strings.TrimSpace(strVal(merged["token"])) != "" {
			addAuto("webhookSecret", true)
		}
	case "linear":
		if strings.TrimSpace(strVal(merged["apiKey"])) != "" {
			addAuto("webhookSecret", true)
		}
	case "gchat":
		if strings.TrimSpace(strVal(merged["credentials"])) != "" {
			addAuto("webhookSecret", true)
		}
	case "mattermost":
		if strings.TrimSpace(strVal(merged["botToken"])) != "" {
			addAuto("webhookSecret", true)
		}
	}

	if len(autoSet) > 0 {
		autoList := make([]string, 0, len(autoSet))
		for k := range autoSet {
			autoList = append(autoList, k)
		}
		sort.Strings(autoList)
		merged["__autoFields"] = autoList
	} else {
		delete(merged, "__autoFields")
	}

	return merged, generated, nil
}

func (h *handler) syncRemoteChannelWebhookEndpoint(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	id := chi.URLParam(r, "id")
	row, e := h.loadRemoteChannelRow(r.Context(), p.TenantID, id)
	if e != nil {
		writeErr(w, e)
		return
	}
	if e = h.authorizeChannel(r, row); e != nil {
		writeErr(w, e)
		return
	}
	updated, authErr := h.syncChannelWebhookLifecycle(r.Context(), p.TenantID, row, "")
	if authErr != nil {
		httpx.Error(w, 400, authErr.Error())
		return
	}
	httpx.JSON(w, 200, map[string]any{"ok": true, "binding": h.bindingView(p.TenantID, updated)})
}

func (h *handler) syncAllEnabledWebhooks(ctx context.Context) {
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(h.deps.PublicURL)), "https://") {
		return
	}
	var rows []models.AgentChannelBinding
	if err := h.deps.Gorm.WithContext(ctx).
		Where("enabled = ? AND platform IN ?", true, []string{"telegram", "webex"}).
		Find(&rows).Error; err != nil {
		return
	}
	for _, b := range rows {
		if ctx.Err() != nil || b.ID == nil {
			return
		}
		_, _ = h.syncChannelWebhookLifecycle(ctx, b.TenantID, bindingRow(b), "")
	}
}

func (h *handler) saveChannelStatusMeta(ctx context.Context, tenant string, row remoteChannelRow, meta map[string]string) remoteChannelRow {
	settings := map[string]any{}
	_ = json.Unmarshal([]byte(row.SettingsJSON), &settings)
	for k, v := range meta {
		if v == "" {
			delete(settings, k)
		} else {
			settings[k] = v
		}
	}
	raw, _ := json.Marshal(settings)
	now := h.now().Format(time.RFC3339Nano)
	_ = h.deps.Gorm.WithContext(ctx).Model(&models.AgentChannelBinding{}).
		Where("tenant_id = ? AND id = ?", tenant, row.ID).
		Updates(map[string]any{"settings_json": string(raw), "updated_at": now}).Error
	if updated, err := h.loadRemoteChannelRow(ctx, tenant, row.ID); err == nil {
		return updated
	}
	row.SettingsJSON = string(raw)
	row.UpdatedAt = now
	return row
}

func (h *handler) syncChannelWebhookLifecycle(ctx context.Context, tenant string, row remoteChannelRow, oldBotToken string) (remoteChannelRow, error) {
	switch row.Platform {
	case "telegram":
		return h.syncTelegramWebhook(ctx, tenant, row, oldBotToken)
	case "webex":
		return h.syncWebexWebhook(ctx, tenant, row)
	default:
		return row, nil
	}
}

func (h *handler) teardownChannelWebhook(ctx context.Context, tenant string, row remoteChannelRow) {
	cfg := h.decryptChannelConfig(tenant, row)
	switch row.Platform {
	case "telegram":
		if tok := strings.TrimSpace(strVal(cfg["botToken"])); tok != "" {
			_ = h.deleteTelegramWebhook(ctx, tok)
		}
	case "webex":
		h.deleteWebexWebhook(ctx, row, cfg)
	}
}

func (h *handler) verifyTelegramBotToken(ctx context.Context, botToken string) (username, firstName string, authErr error) {
	endpoint := telegramAPIBase + "/bot" + url.PathEscape(botToken) + "/getMe"
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", "", nil
	}
	resp, err := h.client.Do(req)
	if err != nil {
		// Network/DNS unreachable (e.g. offline environment); recorded via webhookStatus instead.
		return "", "", nil
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var out struct {
		OK          bool   `json:"ok"`
		ErrorCode   int    `json:"error_code"`
		Description string `json:"description"`
		Result      struct {
			Username  string `json:"username"`
			FirstName string `json:"first_name"`
		} `json:"result"`
	}
	_ = json.Unmarshal(raw, &out)
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusNotFound || out.ErrorCode == 401 || out.ErrorCode == 404 {
		desc := strings.TrimSpace(out.Description)
		if desc == "" {
			desc = "Unauthorized"
		}
		return "", "", fmt.Errorf("Telegram Bot Token 无效: %s", desc)
	}
	if !out.OK {
		return "", "", nil
	}
	return strings.TrimSpace(out.Result.Username), strings.TrimSpace(out.Result.FirstName), nil
}

func (h *handler) syncTelegramWebhook(ctx context.Context, tenant string, row remoteChannelRow, oldBotToken string) (remoteChannelRow, error) {
	cfg := h.decryptChannelConfig(tenant, row)
	botToken := strings.TrimSpace(strVal(cfg["botToken"]))
	if oldBotToken != "" && oldBotToken != botToken {
		_ = h.deleteTelegramWebhook(ctx, oldBotToken)
	}
	if botToken == "" {
		if row.Enabled {
			return row, errors.New("Telegram Bot Token 必填")
		}
		return h.saveChannelStatusMeta(ctx, tenant, row, map[string]string{
			"webhookStatus": "disabled",
			"webhookError":  "",
		}), nil
	}

	// Ensure secretToken is always persisted for legacy bindings too.
	secretToken := strings.TrimSpace(strVal(cfg["secretToken"]))
	if secretToken == "" {
		secretToken = randomWebhookToken(32)
		cfg["secretToken"] = secretToken
		autoFields := []string{"secretToken"}
		for _, v := range asAnySlice(cfg["__autoFields"]) {
			if s, ok := v.(string); ok && s != "" && s != "secretToken" {
				autoFields = append(autoFields, s)
			}
		}
		cfg["__autoFields"] = autoFields
		if rawCfg, err := json.Marshal(cfg); err == nil {
			if enc, err := encrypt(h.deps.Secret, tenant+":"+row.ID, rawCfg); err == nil {
				_ = h.deps.Gorm.WithContext(ctx).Model(&models.AgentChannelBinding{}).
					Where("tenant_id = ? AND id = ?", tenant, row.ID).
					Update("config_enc", enc).Error
				row.ConfigEnc = enc
			}
		}
	}

	botUsername, botName, authErr := h.verifyTelegramBotToken(ctx, botToken)
	if authErr != nil {
		return row, authErr
	}

	meta := map[string]string{}
	if botUsername != "" {
		meta["botUsername"] = botUsername
	}
	if botName != "" {
		meta["botName"] = botName
	}

	if !row.Enabled || row.AgentID == "" {
		_ = h.deleteTelegramWebhook(ctx, botToken)
		meta["webhookStatus"] = "disabled"
		meta["webhookError"] = ""
		return h.saveChannelStatusMeta(ctx, tenant, row, meta), nil
	}

	base := strings.TrimRight(strings.TrimSpace(h.deps.PublicURL), "/")
	webhookURL := base + "/api/remote-channels/" + tenant + "/" + row.ID + "/webhook"
	if !strings.HasPrefix(strings.ToLower(webhookURL), "https://") {
		meta["webhookStatus"] = "pending_https"
		meta["webhookError"] = "Telegram Webhook 需要公网 HTTPS 地址，请配置 PUBLIC_URL 为 https:// 域名后点击重新同步"
		return h.saveChannelStatusMeta(ctx, tenant, row, meta), nil
	}

	if err := h.registerTelegramWebhook(ctx, botToken, webhookURL, secretToken); err != nil {
		meta["webhookStatus"] = "error"
		meta["webhookError"] = err.Error()
		return h.saveChannelStatusMeta(ctx, tenant, row, meta), nil
	}

	go h.registerTelegramCommands(botToken)
	meta["webhookStatus"] = "active"
	meta["webhookError"] = ""
	meta["webhookSyncedAt"] = h.now().Format(time.RFC3339Nano)
	return h.saveChannelStatusMeta(ctx, tenant, row, meta), nil
}

func (h *handler) registerTelegramWebhook(ctx context.Context, botToken, webhookURL, secretToken string) error {
	endpoint := telegramAPIBase + "/bot" + url.PathEscape(botToken) + "/setWebhook"
	body, _ := json.Marshal(map[string]any{
		"url":             webhookURL,
		"secret_token":    secretToken,
		"allowed_updates": []string{"message", "edited_message", "channel_post", "edited_channel_post", "callback_query"},
	})
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			cancel()
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := h.client.Do(req)
		if err != nil {
			cancel()
			lastErr = err
			if ctx.Err() != nil {
				return ctx.Err()
			}
			continue
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		cancel()
		var out struct {
			OK          bool   `json:"ok"`
			Description string `json:"description"`
		}
		_ = json.Unmarshal(raw, &out)
		if resp.StatusCode >= 200 && resp.StatusCode < 300 && out.OK {
			return nil
		}
		if (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500) && attempt < 2 {
			time.Sleep(time.Duration(attempt+1) * 150 * time.Millisecond)
			continue
		}
		desc := strings.TrimSpace(out.Description)
		if desc == "" {
			desc = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return fmt.Errorf("Telegram setWebhook 失败: %s", desc)
	}
	return fmt.Errorf("Telegram setWebhook 请求失败: %w", lastErr)
}

func (h *handler) deleteTelegramWebhook(ctx context.Context, botToken string) error {
	endpoint := telegramAPIBase + "/bot" + url.PathEscape(botToken) + "/deleteWebhook"
	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	body := strings.NewReader(`{"drop_pending_updates":false}`)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

func (h *handler) registerTelegramCommands(botToken string) {
	ctx, cancel := context.WithTimeout(h.deps.RunContext(), 8*time.Second)
	defer cancel()
	endpoint := telegramAPIBase + "/bot" + url.PathEscape(botToken) + "/setMyCommands"
	body, _ := json.Marshal(map[string]any{
		"commands": []map[string]string{
			{"command": "new", "description": "开启新的对话会话"},
			{"command": "status", "description": "查看当前会话状态"},
			{"command": "whoami", "description": "查看当前账号 ID 与权限"},
			{"command": "help", "description": "查看指令说明"},
		},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.client.Do(req)
	if err == nil {
		resp.Body.Close()
	}
}

func webexBaseURL(cfg map[string]any) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(strVal(cfg["baseUrl"])), "/")
	if base == "" {
		base = webexDefaultAPIBase
	}
	return connectorURL(base)
}

func (h *handler) syncWebexWebhook(ctx context.Context, tenant string, row remoteChannelRow) (remoteChannelRow, error) {
	cfg := h.decryptChannelConfig(tenant, row)
	botToken := strings.TrimSpace(strVal(cfg["botToken"]))
	if botToken == "" || !row.Enabled || row.AgentID == "" {
		h.deleteWebexWebhook(ctx, row, cfg)
		return h.saveChannelStatusMeta(ctx, tenant, row, map[string]string{
			"webhookStatus": "disabled",
			"webhookError":  "",
		}), nil
	}
	webhookURL := strings.TrimRight(strings.TrimSpace(h.deps.PublicURL), "/") + "/api/remote-channels/" + tenant + "/" + row.ID + "/webhook"
	if !strings.HasPrefix(strings.ToLower(webhookURL), "https://") {
		return h.saveChannelStatusMeta(ctx, tenant, row, map[string]string{
			"webhookStatus": "pending_https",
			"webhookError":  "Webex Webhook 需要公网 HTTPS 地址（PUBLIC_URL）",
		}), nil
	}
	base, err := webexBaseURL(cfg)
	if err != nil {
		return h.saveChannelStatusMeta(ctx, tenant, row, map[string]string{
			"webhookStatus": "error",
			"webhookError":  err.Error(),
		}), nil
	}
	secret := strings.TrimSpace(strVal(cfg["webhookSecret"]))
	var settings map[string]any
	_ = json.Unmarshal([]byte(row.SettingsJSON), &settings)
	existingID := strings.TrimSpace(strVal(settings["__webexWebhookId"]))
	if existingID != "" {
		_ = h.deleteWebexWebhookByID(ctx, base, botToken, existingID)
	}
	payload, _ := json.Marshal(map[string]any{
		"name":      "zakura-" + row.ID,
		"targetUrl": webhookURL,
		"resource":  "messages",
		"event":     "created",
		"secret":    secret,
	})
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, base+"/webhooks", bytes.NewReader(payload))
	if err != nil {
		return row, nil
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+botToken)
	resp, err := h.client.Do(req)
	if err != nil {
		return h.saveChannelStatusMeta(ctx, tenant, row, map[string]string{
			"webhookStatus": "error",
			"webhookError":  err.Error(),
		}), nil
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return h.saveChannelStatusMeta(ctx, tenant, row, map[string]string{
			"webhookStatus": "error",
			"webhookError":  fmt.Sprintf("Webex HTTP %d", resp.StatusCode),
		}), nil
	}
	var created struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &created)
	return h.saveChannelStatusMeta(ctx, tenant, row, map[string]string{
		"__webexWebhookId": created.ID,
		"webhookStatus":    "active",
		"webhookError":     "",
		"webhookSyncedAt":  h.now().Format(time.RFC3339Nano),
	}), nil
}

func (h *handler) deleteWebexWebhook(ctx context.Context, row remoteChannelRow, cfg map[string]any) {
	botToken := strings.TrimSpace(strVal(cfg["botToken"]))
	if botToken == "" {
		return
	}
	var settings map[string]any
	_ = json.Unmarshal([]byte(row.SettingsJSON), &settings)
	webhookID := strings.TrimSpace(strVal(settings["__webexWebhookId"]))
	if webhookID == "" {
		return
	}
	base, err := webexBaseURL(cfg)
	if err != nil {
		return
	}
	_ = h.deleteWebexWebhookByID(ctx, base, botToken, webhookID)
}

func (h *handler) deleteWebexWebhookByID(ctx context.Context, base, botToken, webhookID string) error {
	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodDelete, base+"/webhooks/"+url.PathEscape(webhookID), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+botToken)
	resp, err := h.client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// ---------------------------------------------------------------------------
// Inbound Webhook Handshakes & Platform-Specific Signature Verification
// ---------------------------------------------------------------------------

func (h *handler) remoteWebhookVerifyGet(w http.ResponseWriter, r *http.Request, tenant, bindingID string) {
	var binding models.AgentChannelBinding
	if err := h.deps.Gorm.WithContext(r.Context()).Where("tenant_id = ? AND id = ?", tenant, bindingID).First(&binding).Error; err != nil || !binding.Enabled {
		httpx.Error(w, http.StatusNotFound, "Channel not found")
		return
	}
	cfgRaw, err := decrypt(h.deps.Secret, tenant+":"+bindingID, binding.ConfigEnc)
	if err != nil {
		httpx.Error(w, http.StatusUnauthorized, "invalid channel configuration")
		return
	}
	var cfg map[string]any
	if json.Unmarshal(cfgRaw, &cfg) != nil {
		httpx.Error(w, http.StatusUnauthorized, "invalid channel configuration")
		return
	}
	q := r.URL.Query()
	mode := strings.TrimSpace(q.Get("hub.mode"))
	verifyTok := strings.TrimSpace(q.Get("hub.verify_token"))
	challenge := q.Get("hub.challenge")
	expected := strings.TrimSpace(strVal(cfg["verifyToken"]))
	if (binding.Platform == "whatsapp" || binding.Platform == "messenger") &&
		mode == "subscribe" && expected != "" &&
		subtle.ConstantTimeCompare([]byte(verifyTok), []byte(expected)) == 1 {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, challenge)
		return
	}
	httpx.Error(w, http.StatusForbidden, "verification failed")
}

func constantTimeEqual(a, b string) bool {
	if a == "" || b == "" || len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func verifyHMACSHA256Hex(secret string, data []byte, givenHex string) bool {
	secret = strings.TrimSpace(secret)
	givenHex = strings.TrimSpace(strings.ToLower(givenHex))
	if secret == "" || givenHex == "" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(data)
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(givenHex), []byte(expected))
}

func verifyHMACSHA1Hex(secret string, data []byte, givenHex string) bool {
	secret = strings.TrimSpace(secret)
	givenHex = strings.TrimSpace(strings.ToLower(givenHex))
	if secret == "" || givenHex == "" {
		return false
	}
	mac := hmac.New(sha1.New, []byte(secret))
	mac.Write(data)
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(givenHex), []byte(expected))
}

func verifyRemoteWebhook(platform string, cfg map[string]any, r *http.Request, body []byte, now time.Time, publicURL string) bool {
	head := r.Header
	switch platform {
	case "telegram":
		secret := strings.TrimSpace(strVal(cfg["secretToken"]))
		if secret == "" {
			secret = strings.TrimSpace(strVal(cfg["webhookSecret"]))
		}
		given := strings.TrimSpace(head.Get("X-Telegram-Bot-Api-Secret-Token"))
		return constantTimeEqual(given, secret)

	case "slack":
		return verifyWebhook("slack", cfg, head, body, now)

	case "github":
		return verifyWebhook("github", cfg, head, body, now)

	case "whatsapp", "messenger":
		secret := strings.TrimSpace(strVal(cfg["appSecret"]))
		if secret == "" {
			secret = strings.TrimSpace(strVal(cfg["webhookSecret"]))
		}
		given := strings.TrimPrefix(strings.TrimSpace(head.Get("X-Hub-Signature-256")), "sha256=")
		if given != "" {
			return verifyHMACSHA256Hex(secret, body, given)
		}
		return verifyWebhook(platform, map[string]any{"webhookSecret": secret}, head, body, now)

	case "discord":
		pubHex := strings.TrimSpace(strVal(cfg["publicKey"]))
		sigHex := strings.TrimSpace(head.Get("X-Signature-Ed25519"))
		ts := strings.TrimSpace(head.Get("X-Signature-Timestamp"))
		if pubHex != "" && sigHex != "" && ts != "" {
			pubBytes, err1 := hex.DecodeString(pubHex)
			sigBytes, err2 := hex.DecodeString(sigHex)
			if err1 == nil && err2 == nil && len(pubBytes) == ed25519.PublicKeySize && len(sigBytes) == ed25519.SignatureSize {
				msg := make([]byte, 0, len(ts)+len(body))
				msg = append(msg, []byte(ts)...)
				msg = append(msg, body...)
				return ed25519.Verify(ed25519.PublicKey(pubBytes), msg, sigBytes)
			}
			return false
		}
		return verifyWebhook(platform, cfg, head, body, now)

	case "linear":
		secret := strings.TrimSpace(strVal(cfg["webhookSecret"]))
		if linSig := strings.TrimSpace(head.Get("Linear-Signature")); linSig != "" {
			return verifyHMACSHA256Hex(secret, body, strings.TrimPrefix(linSig, "sha256="))
		}
		return verifyWebhook(platform, cfg, head, body, now)

	case "webex":
		secret := strings.TrimSpace(strVal(cfg["webhookSecret"]))
		if sparkSig := strings.TrimSpace(head.Get("X-Spark-Signature")); sparkSig != "" {
			return verifyHMACSHA1Hex(secret, body, sparkSig) || verifyHMACSHA256Hex(secret, body, sparkSig)
		}
		return verifyWebhook(platform, cfg, head, body, now)

	case "twilio":
		authToken := strings.TrimSpace(strVal(cfg["authToken"]))
		twilioSig := strings.TrimSpace(head.Get("X-Twilio-Signature"))
		if authToken != "" && twilioSig != "" {
			fullURL := strings.TrimRight(strings.TrimSpace(publicURL), "/") + r.URL.RequestURI()
			if verifyTwilioSignature(authToken, fullURL, head.Get("Content-Type"), body, twilioSig) {
				return true
			}
		}
		return verifyWebhook(platform, map[string]any{"webhookSecret": authToken}, head, body, now)

	case "resend":
		secret := strings.TrimSpace(strVal(cfg["webhookSecret"]))
		if svixID := strings.TrimSpace(head.Get("svix-id")); svixID != "" {
			return verifySvixSignature(secret, svixID, head.Get("svix-timestamp"), head.Get("svix-signature"), body, now)
		}
		return verifyWebhook(platform, cfg, head, body, now)

	case "mattermost":
		secret := strings.TrimSpace(strVal(cfg["webhookSecret"]))
		if secret == "" {
			secret = strings.TrimSpace(strVal(cfg["token"]))
		}
		if authHeader := strings.TrimSpace(head.Get("Authorization")); authHeader != "" && secret != "" {
			tok := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(authHeader, "Token "), "Bearer "))
			if constantTimeEqual(tok, secret) {
				return true
			}
		}
		if secret != "" {
			var bodyMap map[string]any
			if json.Unmarshal(body, &bodyMap) == nil {
				if tok := strings.TrimSpace(strVal(bodyMap["token"])); constantTimeEqual(tok, secret) {
					return true
				}
			}
		}
		return verifyWebhook(platform, cfg, head, body, now)

	default:
		secret := strings.TrimSpace(strVal(cfg["webhookSecret"]))
		if secret == "" {
			secret = strings.TrimSpace(strVal(cfg["signingSecret"]))
		}
		if secret == "" {
			secret = strings.TrimSpace(strVal(cfg["token"]))
		}
		if secret == "" {
			secret = strings.TrimSpace(strVal(cfg["appPassword"]))
		}
		if authHeader := strings.TrimSpace(head.Get("Authorization")); strings.HasPrefix(authHeader, "Bearer ") && secret != "" {
			if constantTimeEqual(strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer ")), secret) {
				return true
			}
		}
		return verifyWebhook(platform, map[string]any{"webhookSecret": secret}, head, body, now)
	}
}

func verifyTwilioSignature(authToken, fullURL, contentType string, body []byte, givenSig string) bool {
	var data strings.Builder
	data.WriteString(fullURL)
	if strings.Contains(strings.ToLower(contentType), "application/x-www-form-urlencoded") {
		vals, err := url.ParseQuery(string(body))
		if err != nil {
			return false
		}
		keys := make([]string, 0, len(vals))
		for k := range vals {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			for _, v := range vals[k] {
				data.WriteString(k)
				data.WriteString(v)
			}
		}
	}
	mac := hmac.New(sha1.New, []byte(authToken))
	mac.Write([]byte(data.String()))
	expected := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(givenSig), []byte(expected))
}

func verifySvixSignature(secret, msgID, tsStr, sigHeader string, body []byte, now time.Time) bool {
	if secret == "" || msgID == "" || !webhookTimestampFresh(tsStr, now) || sigHeader == "" {
		return false
	}
	rawKey := []byte(secret)
	if strings.HasPrefix(secret, "whsec_") {
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
		if err != nil {
			return false
		}
		rawKey = decoded
	}
	signed := []byte(msgID + "." + strings.TrimSpace(tsStr) + "." + string(body))
	mac := hmac.New(sha256.New, rawKey)
	mac.Write(signed)
	expected := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	for _, part := range strings.Fields(sigHeader) {
		for _, candidate := range strings.Split(part, ",") {
			if after, ok := strings.CutPrefix(strings.TrimSpace(candidate), "v1,"); ok {
				if hmac.Equal([]byte(after), []byte(expected)) {
					return true
				}
			}
		}
		if after, ok := strings.CutPrefix(strings.TrimSpace(part), "v1,"); ok {
			if hmac.Equal([]byte(after), []byte(expected)) {
				return true
			}
		}
	}
	return false
}

func parseRemoteWebhookPayload(platform, contentType string, raw []byte) (map[string]any, error) {
	if strings.Contains(strings.ToLower(contentType), "application/x-www-form-urlencoded") {
		vals, err := url.ParseQuery(string(raw))
		if err != nil {
			return nil, err
		}
		if platform == "slack" && vals.Get("payload") != "" {
			return webhookObject([]byte(vals.Get("payload")))
		}
		out := make(map[string]any, len(vals))
		for k, v := range vals {
			if len(v) > 0 {
				out[k] = v[0]
			}
		}
		return out, nil
	}
	return webhookObject(raw)
}

func remoteWebhookChallengeResponse(platform string, payload map[string]any) (map[string]any, bool) {
	switch platform {
	case "slack":
		if strVal(payload["type"]) == "url_verification" {
			return map[string]any{"challenge": strVal(payload["challenge"])}, true
		}
	case "discord":
		if identityValue(payload["type"]) == "1" {
			return map[string]any{"type": 1}, true
		}
	}
	return nil, false
}

func shouldIgnoreRemoteWebhookEvent(platform string, payload map[string]any) bool {
	switch platform {
	case "telegram":
		for _, key := range []string{"message", "edited_message", "channel_post", "edited_channel_post"} {
			if msg := objectValue(payload, key); msg != nil {
				if from := objectValue(msg, "from"); from != nil {
					if isBot, _ := from["is_bot"].(bool); isBot {
						return true
					}
				}
				// Ignore service-only updates with neither text nor caption.
				if strings.TrimSpace(strVal(msg["text"])) == "" && strings.TrimSpace(strVal(msg["caption"])) == "" {
					return true
				}
			}
		}
	case "slack":
		if ev := objectValue(payload, "event"); ev != nil {
			if strVal(ev["bot_id"]) != "" || strVal(ev["subtype"]) == "bot_message" || strVal(ev["subtype"]) == "message_changed" || strVal(ev["subtype"]) == "message_deleted" {
				return true
			}
		}
	case "discord":
		if author := objectValue(payload, "author"); author != nil {
			if isBot, _ := author["bot"].(bool); isBot {
				return true
			}
		}
		if user := objectValue(objectValue(payload, "member"), "user"); user != nil {
			if isBot, _ := user["bot"].(bool); isBot {
				return true
			}
		}
	case "whatsapp":
		entry := firstObject(payload["entry"])
		change := firstObject(entry["changes"])
		value := objectValue(change, "value")
		if value != nil && firstObject(value["messages"]) == nil && firstObject(value["statuses"]) != nil {
			return true
		}
	case "messenger":
		entry := firstObject(payload["entry"])
		messaging := firstObject(entry["messaging"])
		if messaging != nil && objectValue(messaging, "message") == nil && objectValue(messaging, "postback") == nil {
			return true
		}
	case "webex":
		if data := objectValue(payload, "data"); data != nil {
			if strings.HasSuffix(strings.ToLower(strings.TrimSpace(strVal(data["personEmail"]))), "@webex.bot") {
				return true
			}
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Thread Resolution, Slash Commands, and Outbound Delivery
// ---------------------------------------------------------------------------

func extractRemoteThreadKey(platform string, p map[string]any) string {
	switch platform {
	case "telegram":
		for _, key := range []string{"message", "edited_message", "channel_post", "edited_channel_post"} {
			if msg := objectValue(p, key); msg != nil {
				chatID := identityValue(objectValue(msg, "chat")["id"])
				if chatID != "" {
					if topicID := identityValue(msg["message_thread_id"]); topicID != "" {
						return chatID + ":topic:" + topicID
					}
					return chatID
				}
			}
		}
		if cb := objectValue(p, "callback_query"); cb != nil {
			if msg := objectValue(cb, "message"); msg != nil {
				chatID := identityValue(objectValue(msg, "chat")["id"])
				if chatID != "" {
					if topicID := identityValue(msg["message_thread_id"]); topicID != "" {
						return chatID + ":topic:" + topicID
					}
					return chatID
				}
			}
		}
	case "slack":
		if ev := objectValue(p, "event"); ev != nil {
			ch := identityValue(ev["channel"])
			ts := identityValue(ev["thread_ts"])
			if ch != "" && ts != "" {
				return ch + ":" + ts
			}
			if ch != "" {
				return ch
			}
		}
		if ch := identityValue(p["channel_id"]); ch != "" {
			return ch
		}
	case "discord":
		if ch := identityValue(p["channel_id"]); ch != "" {
			return ch
		}
	case "whatsapp":
		entry := firstObject(p["entry"])
		change := firstObject(entry["changes"])
		value := objectValue(change, "value")
		msg := firstObject(value["messages"])
		if from := identityValue(msg["from"]); from != "" {
			return from
		}
	case "messenger":
		entry := firstObject(p["entry"])
		messaging := firstObject(entry["messaging"])
		if sid := identityValue(objectValue(messaging, "sender")["id"]); sid != "" {
			return sid
		}
	case "webex":
		if rid := identityValue(objectValue(p, "data")["roomId"]); rid != "" {
			return rid
		}
	case "mattermost":
		ch := identityValue(p["channel_id"])
		root := identityValue(p["root_id"])
		if ch != "" && root != "" {
			return ch + ":" + root
		}
		if ch != "" {
			return ch
		}
	case "twilio":
		for _, k := range []string{"From", "from"} {
			if v := identityValue(p[k]); v != "" {
				return v
			}
		}
	case "resend":
		data := objectValue(p, "data")
		from := emailAddress(identityValue(data["from"]))
		subj := strings.TrimSpace(strVal(data["subject"]))
		if from != "" {
			return from + ":" + subj
		}
	case "github":
		repo := strings.TrimSpace(strVal(objectValue(p, "repository")["full_name"]))
		num := identityValue(objectValue(p, "issue")["number"])
		if num == "" {
			num = identityValue(objectValue(p, "pull_request")["number"])
		}
		if repo != "" && num != "" {
			return repo + "#" + num
		}
	case "linear":
		data := objectValue(p, "data")
		if issueID := identityValue(data["issueId"]); issueID != "" {
			return issueID
		}
		if id := identityValue(data["id"]); id != "" {
			return id
		}
	}
	if sender, ok := remoteWebhookSender(platform, p); ok && sender.UserKey != "" {
		return sender.UserKey
	}
	return "default"
}

type pendingNotifyTask struct {
	cfg       map[string]any
	threadKey string
	userKey   string
}

func (h *handler) sendTelegramPendingAccessNotice(task pendingNotifyTask) {
	ctx, cancel := context.WithTimeout(h.deps.RunContext(), 8*time.Second)
	defer cancel()
	msg := fmt.Sprintf("👋 你好！当前渠道启用了白名单访问控制。\n你的 Telegram 用户 ID：%s\n已自动提交访问申请，请在 Zakura 控制台「消息平台」中点击批准（或开启开放访问）。", task.userKey)
	_ = h.sendPlatformText(ctx, "telegram", task.cfg, task.threadKey, msg)
}

func (h *handler) answerTelegramCallbackQuery(cfg map[string]any, callbackID string) {
	botToken := strings.TrimSpace(strVal(cfg["botToken"]))
	if botToken == "" || callbackID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(h.deps.RunContext(), 5*time.Second)
	defer cancel()
	endpoint := telegramAPIBase + "/bot" + url.PathEscape(botToken) + "/answerCallbackQuery"
	body, _ := json.Marshal(map[string]any{"callback_query_id": callbackID})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if resp, err := h.client.Do(req); err == nil {
		resp.Body.Close()
	}
}

type slashCommandTask struct {
	platform  string
	cfg       map[string]any
	threadKey string
	replyText string
}

func parseBotSlashCommand(text string) (cmd, rest string, ok bool) {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "/") {
		return "", "", false
	}
	first, tail, _ := strings.Cut(trimmed[1:], " ")
	if idx := strings.IndexByte(first, '\n'); idx >= 0 {
		tail = strings.TrimSpace(first[idx+1:] + " " + tail)
		first = first[:idx]
	}
	if atIdx := strings.IndexByte(first, '@'); atIdx >= 0 {
		first = first[:atIdx]
	}
	first = strings.ToLower(strings.TrimSpace(first))
	if first == "" {
		return "", "", false
	}
	return first, strings.TrimSpace(tail), true
}

func (h *handler) planRemoteSlashCommand(tx *gorm.DB, tenant string, binding models.AgentChannelBinding, cfg map[string]any, payload map[string]any, sender remoteSender) (*slashCommandTask, bool) {
	if binding.ID == nil {
		return nil, false
	}
	text := extractInboundText(binding.Platform, payload)
	cmd, rest, ok := parseBotSlashCommand(text)
	if !ok {
		return nil, false
	}
	threadKey := extractRemoteThreadKey(binding.Platform, payload)
	if threadKey == "" {
		return nil, false
	}
	switch cmd {
	case "start":
		if rest != "" {
			// "/start <deep-link-or-prompt>" forwards the trailing message to the Agent.
			setInboundOverrideText(payload, rest)
			return nil, false
		}
		return &slashCommandTask{
			platform:  binding.Platform,
			cfg:       cfg,
			threadKey: threadKey,
			replyText: "👋 已连接 Zakura Agent，直接发送消息即可开始对话。\n\n常用指令：\n/new - 开启新会话\n/status - 查看当前会话状态\n/whoami - 查看你的用户 ID",
		}, true

	case "help":
		return &slashCommandTask{
			platform:  binding.Platform,
			cfg:       cfg,
			threadKey: threadKey,
			replyText: "可用指令：\n/new - 开启全新对话上下文\n/status - 查看当前绑定 Agent 与会话状态\n/whoami - 查看当前平台用户 ID\n/help - 显示本帮助",
		}, true

	case "whoami", "id":
		uid := sender.UserKey
		if uid == "" {
			uid = "unknown"
		}
		return &slashCommandTask{
			platform:  binding.Platform,
			cfg:       cfg,
			threadKey: threadKey,
			replyText: fmt.Sprintf("平台：%s\n用户 ID：%s\n访问权限：已授权", binding.Platform, uid),
		}, true

	case "new", "reset":
		_ = tx.Where("tenant_id = ? AND binding_id = ? AND external_thread_key = ?", tenant, *binding.ID, threadKey).
			Delete(&models.AgentChannelThread{}).Error
		if rest != "" {
			setInboundOverrideText(payload, rest)
			return nil, false
		}
		return &slashCommandTask{
			platform:  binding.Platform,
			cfg:       cfg,
			threadKey: threadKey,
			replyText: "✨ 已开启新会话，接下来的消息将使用全新的上下文。",
		}, true

	case "status":
		var thread models.AgentChannelThread
		err := tx.Where("tenant_id = ? AND binding_id = ? AND external_thread_key = ?", tenant, *binding.ID, threadKey).
			First(&thread).Error
		reply := "当前还没有活跃会话，直接发送消息即可创建。"
		if err == nil && thread.SessionID != "" {
			reply = fmt.Sprintf("当前会话 ID：%s\n发送 /new 可随时开启新会话。", thread.SessionID)
		}
		return &slashCommandTask{
			platform:  binding.Platform,
			cfg:       cfg,
			threadKey: threadKey,
			replyText: reply,
		}, true
	}
	return nil, false
}

func setInboundOverrideText(payload map[string]any, text string) {
	payload["__overrideText"] = text
}

func (h *handler) executeRemoteSlashCommand(task slashCommandTask) {
	ctx, cancel := context.WithTimeout(h.deps.RunContext(), 10*time.Second)
	defer cancel()
	_ = h.sendPlatformText(ctx, task.platform, task.cfg, task.threadKey, task.replyText)
}

func (h *handler) processRemoteBindingEvent(ctx context.Context, tenant, bindingID, agentID, platform, content string, p map[string]any) error {
	if override, ok := p["__overrideText"].(string); ok && strings.TrimSpace(override) != "" {
		content = strings.TrimSpace(override)
	}
	row, err := h.loadRemoteChannelRow(ctx, tenant, bindingID)
	if err != nil {
		return err
	}
	var settings map[string]any
	_ = json.Unmarshal([]byte(row.SettingsJSON), &settings)
	var modelPtr *string
	if m := strings.TrimSpace(strVal(settings["model"])); m != "" {
		modelPtr = &m
	}

	threadKey := extractRemoteThreadKey(platform, p)
	sender, _ := remoteWebhookSender(platform, p)

	originMap := map[string]any{
		"source":            "remote",
		"channel":           platform,
		"platform":          platform,
		"bindingId":         bindingID,
		"externalThreadKey": threadKey,
		"userId":            sender.UserKey,
	}
	originRaw, _ := json.Marshal(originMap)

	sessionID, err := h.resolveOrCreateRemoteSession(ctx, tenant, bindingID, agentID, platform, threadKey, sender, modelPtr, originRaw)
	if err != nil {
		return err
	}
	_, _, err = h.runtimeService.Start(ctx, internalruntime.TurnRequest{
		Tenant:          tenant,
		Agent:           agentID,
		Session:         sessionID,
		Content:         content,
		QueueOnConflict: true,
		UserID:          sender.UserKey,
		UserName:        sender.DisplayName,
	})
	return err
}

func (h *handler) resolveOrCreateRemoteSession(
	ctx context.Context,
	tenant, bindingID, agentID, platform, threadKey string,
	sender remoteSender,
	modelPtr *string,
	originRaw json.RawMessage,
) (string, error) {
	now := h.now().Format(time.RFC3339Nano)
	var existing models.AgentChannelThread
	if err := h.deps.Gorm.WithContext(ctx).
		Where("tenant_id = ? AND binding_id = ? AND external_thread_key = ?", tenant, bindingID, threadKey).
		First(&existing).Error; err == nil && existing.SessionID != "" {
		if sess, getErr := h.runtimeStore.GetSession(ctx, tenant, agentID, existing.SessionID); getErr == nil && sess.ID != "" {
			updates := map[string]any{"last_event_at": now, "updated_at": now}
			if sender.UserKey != "" {
				updates["external_user_key"] = sender.UserKey
			}
			_ = h.deps.Gorm.WithContext(ctx).Model(&models.AgentChannelThread{}).
				Where("id = ?", existing.ID).Updates(updates).Error
			return sess.ID, nil
		}
	}

	title := "Inbound from " + platform
	if sender.DisplayName != "" {
		title = platform + " · " + sender.DisplayName
	}
	session, err := h.runtimeStore.CreateSession(ctx, tenant, "", agentID, internalruntime.Session{
		Title:  title,
		Kind:   "chat",
		Model:  modelPtr,
		Origin: originRaw,
	})
	if err != nil {
		return "", err
	}
	var userKeyPtr *string
	if sender.UserKey != "" {
		u := sender.UserKey
		userKeyPtr = &u
	}
	threadRow := models.AgentChannelThread{
		ID:                strPtr(h.id()),
		TenantID:          tenant,
		BindingID:         bindingID,
		SessionID:         session.ID,
		ExternalThreadKey: threadKey,
		ExternalUserKey:   userKeyPtr,
		LastEventAt:       &now,
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	err = h.deps.Gorm.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "binding_id"}, {Name: "external_thread_key"}},
		DoUpdates: clause.AssignmentColumns([]string{"session_id", "external_user_key", "last_event_at", "updated_at"}),
	}).Create(&threadRow).Error
	if err != nil {
		return "", err
	}
	return session.ID, nil
}

func (h *handler) fetchWebexMessageText(ctx context.Context, tenant, bindingID, messageID string) string {
	row, err := h.loadRemoteChannelRow(ctx, tenant, bindingID)
	if err != nil {
		return ""
	}
	cfg := h.decryptChannelConfig(tenant, row)
	botToken := strings.TrimSpace(strVal(cfg["botToken"]))
	if botToken == "" {
		return ""
	}
	base, err := webexBaseURL(cfg)
	if err != nil {
		return ""
	}
	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, base+"/messages/"+url.PathEscape(messageID), nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Authorization", "Bearer "+botToken)
	resp, err := h.client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	var msg struct {
		Text     string `json:"text"`
		Markdown string `json:"markdown"`
	}
	_ = json.Unmarshal(raw, &msg)
	if strings.TrimSpace(msg.Text) != "" {
		return strings.TrimSpace(msg.Text)
	}
	return strings.TrimSpace(msg.Markdown)
}

// ---------------------------------------------------------------------------
// Zero-Polling Run Lifecycle Hooks (Typing Indicator & Automatic Outbound Reply)
// ---------------------------------------------------------------------------

type remoteOriginEnvelope struct {
	Source            string `json:"source"`
	Platform          string `json:"platform"`
	BindingID         string `json:"bindingId"`
	ExternalThreadKey string `json:"externalThreadKey"`
}

func (h *handler) onRemoteRunStart(ctx context.Context, tenant, _, _, _ string, originRaw json.RawMessage, done <-chan struct{}) {
	var origin remoteOriginEnvelope
	if json.Unmarshal(originRaw, &origin) != nil || origin.BindingID == "" || origin.ExternalThreadKey == "" {
		return
	}
	if origin.Platform != "telegram" {
		return
	}
	row, err := h.loadRemoteChannelRow(ctx, tenant, origin.BindingID)
	if err != nil || !row.Enabled {
		return
	}
	cfg := h.decryptChannelConfig(tenant, row)
	h.sendTelegramTyping(ctx, cfg, origin.ExternalThreadKey)

	ticker := time.NewTicker(4 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ctx.Done():
			return
		case <-ticker.C:
			h.sendTelegramTyping(ctx, cfg, origin.ExternalThreadKey)
		}
	}
}

func (h *handler) sendTelegramTyping(ctx context.Context, cfg map[string]any, threadKey string) {
	botToken := strings.TrimSpace(strVal(cfg["botToken"]))
	if botToken == "" {
		return
	}
	chatID, topicID := splitTelegramThreadKey(threadKey)
	if chatID == "" {
		return
	}
	payload := map[string]any{"chat_id": chatID, "action": "typing"}
	if topicID != 0 {
		payload["message_thread_id"] = topicID
	}
	body, _ := json.Marshal(payload)
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, telegramAPIBase+"/bot"+url.PathEscape(botToken)+"/sendChatAction", bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if resp, err := h.client.Do(req); err == nil {
		resp.Body.Close()
	}
}

func (h *handler) onRemoteRunEnd(tenant, _, sessionID, runID, status string, errText *string, originRaw json.RawMessage) {
	var origin remoteOriginEnvelope
	if json.Unmarshal(originRaw, &origin) != nil || origin.BindingID == "" || origin.ExternalThreadKey == "" {
		return
	}
	ctx, cancel := context.WithTimeout(h.deps.RunContext(), 30*time.Second)
	defer cancel()

	// If the Agent already sent visible messages via chat_reply during this run, do not duplicate.
	var explicitCount int64
	if err := h.deps.Gorm.WithContext(ctx).Table("cloud_agent_events").
		Where("session_id = ? AND run_id = ? AND type = 'bot_message'", sessionID, runID).
		Count(&explicitCount).Error; err == nil && explicitCount > 0 {
		return
	}

	var replyText string
	if status == "completed" {
		var assistantRows []struct {
			Payload string `gorm:"column:payload_json"`
		}
		if err := h.deps.Gorm.WithContext(ctx).Table("cloud_agent_events").
			Select("payload_json").
			Where("session_id = ? AND run_id = ? AND type = 'assistant_message'", sessionID, runID).
			Order("seq DESC").Limit(1).Scan(&assistantRows).Error; err == nil && len(assistantRows) > 0 {
			var p struct {
				Content string `json:"content"`
			}
			_ = json.Unmarshal([]byte(assistantRows[0].Payload), &p)
			replyText = strings.TrimSpace(p.Content)
		}
	} else if status == "failed" && errText != nil && strings.TrimSpace(*errText) != "" {
		replyText = "抱歉，处理消息时遇到错误：" + strings.TrimSpace(*errText)
	}
	if replyText == "" {
		return
	}
	_ = h.deliverRemoteChannelReply(ctx, tenant, origin.BindingID, origin.ExternalThreadKey, replyText)
}

func (h *handler) deliverRemoteChannelReply(ctx context.Context, tenant, bindingID, threadKey, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	row, err := h.loadRemoteChannelRow(ctx, tenant, bindingID)
	if err != nil {
		return err
	}
	if !row.Enabled {
		return errors.New("channel is disabled")
	}
	cfg := h.decryptChannelConfig(tenant, row)
	return h.sendPlatformText(ctx, row.Platform, cfg, threadKey, text)
}

func splitTextChunks(text string, maxRunes int) []string {
	if utf8.RuneCountInString(text) <= maxRunes {
		return []string{text}
	}
	runes := []rune(text)
	var chunks []string
	for len(runes) > 0 {
		if len(runes) <= maxRunes {
			chunks = append(chunks, string(runes))
			break
		}
		cut := maxRunes
		for i := maxRunes; i > maxRunes/2; i-- {
			if runes[i-1] == '\n' {
				cut = i
				break
			}
		}
		chunks = append(chunks, strings.TrimRight(string(runes[:cut]), "\n"))
		runes = runes[cut:]
	}
	return chunks
}

func splitTelegramThreadKey(threadKey string) (chatID string, topicID int64) {
	if chat, topic, ok := strings.Cut(threadKey, ":topic:"); ok {
		n, _ := strconv.ParseInt(strings.TrimSpace(topic), 10, 64)
		return strings.TrimSpace(chat), n
	}
	return strings.TrimSpace(threadKey), 0
}

func (h *handler) sendPlatformText(ctx context.Context, platform string, cfg map[string]any, threadKey, text string) error {
	switch platform {
	case "telegram":
		return h.sendTelegramMessage(ctx, cfg, threadKey, text)
	case "slack":
		return h.sendSlackMessage(ctx, cfg, threadKey, text)
	case "discord":
		return h.sendDiscordMessage(ctx, cfg, threadKey, text)
	case "whatsapp":
		return h.sendWhatsAppMessage(ctx, cfg, threadKey, text)
	case "messenger":
		return h.sendMessengerMessage(ctx, cfg, threadKey, text)
	case "webex":
		return h.sendWebexMessage(ctx, cfg, threadKey, text)
	case "mattermost":
		return h.sendMattermostMessage(ctx, cfg, threadKey, text)
	case "twilio":
		return h.sendTwilioMessage(ctx, cfg, threadKey, text)
	case "resend":
		return h.sendResendMessage(ctx, cfg, threadKey, text)
	case "github":
		return h.sendGitHubComment(ctx, cfg, threadKey, text)
	case "linear":
		return h.sendLinearComment(ctx, cfg, threadKey, text)
	default:
		return nil
	}
}

func (h *handler) sendTelegramMessage(ctx context.Context, cfg map[string]any, threadKey, text string) error {
	botToken := strings.TrimSpace(strVal(cfg["botToken"]))
	if botToken == "" {
		return errors.New("missing Telegram botToken")
	}
	chatID, topicID := splitTelegramThreadKey(threadKey)
	if chatID == "" {
		return errors.New("missing Telegram chat_id")
	}
	endpoint := telegramAPIBase + "/bot" + url.PathEscape(botToken) + "/sendMessage"
	for _, chunk := range splitTextChunks(text, 4000) {
		if err := h.postTelegramChunk(ctx, endpoint, chatID, topicID, chunk, "Markdown"); err != nil {
			// Fallback to plain text if Markdown entity parsing fails on unmatched symbols.
			if errPlain := h.postTelegramChunk(ctx, endpoint, chatID, topicID, chunk, ""); errPlain != nil {
				return errPlain
			}
		}
	}
	return nil
}

func (h *handler) postTelegramChunk(ctx context.Context, endpoint, chatID string, topicID int64, text, parseMode string) error {
	payload := map[string]any{"chat_id": chatID, "text": text}
	if topicID != 0 {
		payload["message_thread_id"] = topicID
	}
	if parseMode != "" {
		payload["parse_mode"] = parseMode
	}
	body, _ := json.Marshal(payload)
	reqCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var out struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	_ = json.Unmarshal(raw, &out)
	if resp.StatusCode >= 200 && resp.StatusCode < 300 && out.OK {
		return nil
	}
	return fmt.Errorf("Telegram sendMessage failed (%d): %s", resp.StatusCode, out.Description)
}

func (h *handler) sendSlackMessage(ctx context.Context, cfg map[string]any, threadKey, text string) error {
	botToken := strings.TrimSpace(strVal(cfg["botToken"]))
	if botToken == "" {
		return errors.New("missing Slack botToken")
	}
	channel, threadTS, _ := strings.Cut(threadKey, ":")
	if channel == "" {
		return errors.New("missing Slack channel")
	}
	payload := map[string]any{"channel": channel, "text": text}
	if threadTS != "" {
		payload["thread_ts"] = threadTS
	}
	return h.postJSONBearer(ctx, "https://slack.com/api/chat.postMessage", botToken, payload)
}

func (h *handler) sendDiscordMessage(ctx context.Context, cfg map[string]any, threadKey, text string) error {
	botToken := strings.TrimSpace(strVal(cfg["botToken"]))
	if botToken == "" || threadKey == "" {
		return errors.New("missing Discord botToken or channelId")
	}
	endpoint := "https://discord.com/api/v10/channels/" + url.PathEscape(threadKey) + "/messages"
	for _, chunk := range splitTextChunks(text, 1950) {
		body, _ := json.Marshal(map[string]any{"content": chunk})
		reqCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			cancel()
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bot "+botToken)
		resp, err := h.client.Do(req)
		cancel()
		if err != nil {
			return err
		}
		resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("Discord send failed: HTTP %d", resp.StatusCode)
		}
	}
	return nil
}

func (h *handler) sendWhatsAppMessage(ctx context.Context, cfg map[string]any, threadKey, text string) error {
	token := strings.TrimSpace(strVal(cfg["accessToken"]))
	phoneID := strings.TrimSpace(strVal(cfg["phoneNumberId"]))
	if token == "" || phoneID == "" || threadKey == "" {
		return errors.New("missing WhatsApp credentials")
	}
	endpoint := "https://graph.facebook.com/v21.0/" + url.PathEscape(phoneID) + "/messages"
	return h.postJSONBearer(ctx, endpoint, token, map[string]any{
		"messaging_product": "whatsapp",
		"to":                threadKey,
		"type":              "text",
		"text":              map[string]any{"body": text},
	})
}

func (h *handler) sendMessengerMessage(ctx context.Context, cfg map[string]any, threadKey, text string) error {
	token := strings.TrimSpace(strVal(cfg["pageAccessToken"]))
	if token == "" || threadKey == "" {
		return errors.New("missing Messenger credentials")
	}
	return h.postJSONBearer(ctx, "https://graph.facebook.com/v21.0/me/messages", token, map[string]any{
		"recipient": map[string]any{"id": threadKey},
		"message":   map[string]any{"text": text},
	})
}

func (h *handler) sendWebexMessage(ctx context.Context, cfg map[string]any, threadKey, text string) error {
	token := strings.TrimSpace(strVal(cfg["botToken"]))
	base, err := webexBaseURL(cfg)
	if err != nil || token == "" || threadKey == "" {
		return errors.New("missing Webex credentials")
	}
	return h.postJSONBearer(ctx, base+"/messages", token, map[string]any{
		"roomId":   threadKey,
		"markdown": text,
	})
}

func (h *handler) sendMattermostMessage(ctx context.Context, cfg map[string]any, threadKey, text string) error {
	token := strings.TrimSpace(strVal(cfg["botToken"]))
	base, err := connectorURL(strings.TrimRight(strings.TrimSpace(strVal(cfg["baseUrl"])), "/"))
	if err != nil || token == "" || threadKey == "" {
		return errors.New("missing Mattermost credentials")
	}
	channelID, rootID, _ := strings.Cut(threadKey, ":")
	payload := map[string]any{"channel_id": channelID, "message": text}
	if rootID != "" && rootID != channelID {
		payload["root_id"] = rootID
	}
	return h.postJSONBearer(ctx, base+"/api/v4/posts", token, payload)
}

func (h *handler) sendTwilioMessage(ctx context.Context, cfg map[string]any, threadKey, text string) error {
	sid := strings.TrimSpace(strVal(cfg["accountSid"]))
	authTok := strings.TrimSpace(strVal(cfg["authToken"]))
	from := strings.TrimSpace(strVal(cfg["phoneNumber"]))
	if sid == "" || authTok == "" || from == "" || threadKey == "" {
		return errors.New("missing Twilio credentials")
	}
	endpoint := "https://api.twilio.com/2010-04-01/Accounts/" + url.PathEscape(sid) + "/Messages.json"
	form := url.Values{}
	form.Set("From", from)
	form.Set("To", threadKey)
	form.Set("Body", text)
	reqCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(sid, authTok)
	resp, err := h.client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Twilio HTTP %d", resp.StatusCode)
	}
	return nil
}

func (h *handler) sendResendMessage(ctx context.Context, cfg map[string]any, threadKey, text string) error {
	apiKey := strings.TrimSpace(strVal(cfg["apiKey"]))
	from := strings.TrimSpace(strVal(cfg["fromAddress"]))
	to, subj, _ := strings.Cut(threadKey, ":")
	if apiKey == "" || from == "" || to == "" {
		return errors.New("missing Resend credentials")
	}
	if subj == "" {
		subj = "Reply from Agent"
	} else if !strings.HasPrefix(strings.ToLower(subj), "re:") {
		subj = "Re: " + subj
	}
	return h.postJSONBearer(ctx, "https://api.resend.com/emails", apiKey, map[string]any{
		"from":    from,
		"to":      []string{to},
		"subject": subj,
		"text":    text,
	})
}

func (h *handler) sendGitHubComment(ctx context.Context, cfg map[string]any, threadKey, text string) error {
	token := strings.TrimSpace(strVal(cfg["token"]))
	repo, num, ok := strings.Cut(threadKey, "#")
	if !ok || token == "" || repo == "" || num == "" {
		return errors.New("missing GitHub token or issue target")
	}
	endpoint := "https://api.github.com/repos/" + repo + "/issues/" + url.PathEscape(num) + "/comments"
	return h.postJSONBearer(ctx, endpoint, token, map[string]any{"body": text})
}

func (h *handler) sendLinearComment(ctx context.Context, cfg map[string]any, threadKey, text string) error {
	apiKey := strings.TrimSpace(strVal(cfg["apiKey"]))
	if apiKey == "" || threadKey == "" {
		return errors.New("missing Linear apiKey or issueId")
	}
	body, _ := json.Marshal(map[string]any{
		"query":     `mutation CommentCreate($issueId: String!, $body: String!) { commentCreate(input: { issueId: $issueId, body: $body }) { success } }`,
		"variables": map[string]any{"issueId": threadKey, "body": text},
	})
	reqCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, "https://api.linear.app/graphql", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", apiKey)
	resp, err := h.client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Linear HTTP %d", resp.StatusCode)
	}
	return nil
}

func (h *handler) postJSONBearer(ctx context.Context, endpoint, token string, payload map[string]any) error {
	body, _ := json.Marshal(payload)
	reqCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := h.client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("outbound webhook reply HTTP %d", resp.StatusCode)
	}
	return nil
}
