// SPDX-License-Identifier: AGPL-3.0-or-later
package integrations

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"hash/fnv"
	"sort"
	"strings"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"gorm.io/gorm"
)

const duplicateBotCode = "channel_duplicate_bot"

// channelIdentityFields are the credential fields that name one bot or app on
// each platform. Two bindings with the same values would register the same
// platform webhook and steal each other's messages.
var channelIdentityFields = map[string][]string{
	"slack":      {"botToken"},
	"teams":      {"appId"},
	"gchat":      {"credentials"},
	"discord":    {"publicKey"},
	"telegram":   {"botToken"},
	"github":     {"token"},
	"linear":     {"apiKey"},
	"whatsapp":   {"phoneNumberId"},
	"twilio":     {"accountSid", "phoneNumber"},
	"messenger":  {"pageAccessToken"},
	"resend":     {"apiKey", "fromAddress"},
	"webex":      {"botToken"},
	"mattermost": {"baseUrl", "botToken"},
	"weixin":     {"accountId"},
}

// channelBotIdentity returns an HMAC fingerprint of the bot a binding talks
// to, or "" when the credentials don't identify one. Where the platform's own
// bot identity is known (the Telegram bot id that getMe reports, which is the
// token's numeric prefix; a Google service account's client_email) that is
// fingerprinted instead of the secret, so rotating a token keeps the identity.
// Only the fingerprint ever leaves this function.
func channelBotIdentity(secret []byte, tenant, platform string, cfg map[string]any) string {
	fields, ok := channelIdentityFields[platform]
	if !ok || len(cfg) == 0 {
		return ""
	}
	parts := make([]string, 0, len(fields))
	for _, key := range fields {
		value := strings.TrimSpace(strVal(cfg[key]))
		if value == "" {
			return ""
		}
		switch {
		case platform == "telegram" && key == "botToken":
			if id, _, found := strings.Cut(value, ":"); found && id != "" && strings.Trim(id, "0123456789") == "" {
				value = "bot-id:" + id
			}
		case platform == "gchat" && key == "credentials":
			var account struct {
				ClientEmail string `json:"client_email"`
			}
			if json.Unmarshal([]byte(value), &account) == nil && strings.TrimSpace(account.ClientEmail) != "" {
				value = "client-email:" + strings.ToLower(strings.TrimSpace(account.ClientEmail))
			}
		case key == "baseUrl":
			value = strings.TrimRight(strings.ToLower(value), "/")
		case key == "fromAddress":
			value = strings.ToLower(value)
		}
		parts = append(parts, key+"="+value)
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("zakura-channel-identity:v1\x00" + tenant + "\x00" + platform + "\x00" + strings.Join(parts, "\x00")))
	return hex.EncodeToString(mac.Sum(nil))
}

// duplicateChannelBot finds another binding in the tenant that talks to the
// same bot as cfg. zakurabot bindings are per device and never compared.
func (h *handler) duplicateChannelBot(db *gorm.DB, tenant, platform, selfID string, cfg map[string]any) (*remoteChannelRow, error) {
	if platform == "zakurabot" {
		return nil, nil
	}
	identity := channelBotIdentity(h.deps.Secret, tenant, platform, cfg)
	if identity == "" {
		return nil, nil
	}
	var rows []models.AgentChannelBinding
	query := db.Where("tenant_id = ? AND platform = ? AND config_enc <> ''", tenant, platform)
	if selfID != "" {
		query = query.Where("id <> ?", selfID)
	}
	if err := query.Order("created_at").Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, b := range rows {
		row := bindingRow(b)
		other := channelBotIdentity(h.deps.Secret, tenant, platform, h.decryptChannelConfig(tenant, row))
		if other != "" && hmac.Equal([]byte(other), []byte(identity)) {
			return &row, nil
		}
	}
	return nil, nil
}

// writeChannelExclusive runs the duplicate check and the write in one
// transaction. On Postgres an advisory lock per tenant and platform makes
// concurrent writers wait for each other; SQLite has a single writer, so the
// shared transaction is enough there. A non-nil row means cfg's bot is taken
// and nothing was written.
func (h *handler) writeChannelExclusive(ctx context.Context, tenant, platform, selfID string, cfg map[string]any, write func(tx *gorm.DB) error) (*remoteChannelRow, error) {
	var dup *remoteChannelRow
	err := h.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if h.deps.Dialect == "postgres" {
			key := fnv.New64a()
			_, _ = key.Write([]byte("channel-bot:" + tenant + "\x00" + platform))
			if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", int64(key.Sum64())).Error; err != nil {
				return err
			}
		}
		found, err := h.duplicateChannelBot(tx, tenant, platform, selfID, cfg)
		if err != nil || found != nil {
			dup = found
			return err
		}
		return write(tx)
	})
	return dup, err
}

// markDuplicateBots flags listed bindings that share a bot with an older
// binding anywhere in the tenant, for connections created before duplicates
// were refused. all is every binding of the tenant; views are keyed by id.
func (h *handler) markDuplicateBots(tenant string, all []remoteChannelRow, views map[string]map[string]any) {
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].CreatedAt != all[j].CreatedAt {
			return all[i].CreatedAt < all[j].CreatedAt
		}
		return all[i].ID < all[j].ID
	})
	type first struct{ id, label string }
	seen := map[string]first{}
	for _, row := range all {
		if row.Platform == "zakurabot" || row.ConfigEnc == "" {
			continue
		}
		identity := channelBotIdentity(h.deps.Secret, tenant, row.Platform, h.decryptChannelConfig(tenant, row))
		if identity == "" {
			continue
		}
		key := row.Platform + "\x00" + identity
		prior, ok := seen[key]
		if !ok {
			seen[key] = first{id: row.ID, label: row.Label}
			continue
		}
		if view, listed := views[row.ID]; listed {
			label := prior.label
			if label == "" {
				label = row.Platform
			}
			view["duplicateOf"] = map[string]any{"id": prior.id, "label": label}
		}
	}
}

func duplicateBotBody(existing remoteChannelRow) map[string]any {
	name := strings.TrimSpace(existing.Label)
	if name == "" {
		name = existing.Platform
	}
	return map[string]any{
		"error":      "这个机器人已经在连接「" + name + "」中使用，同一个机器人只能连接一次。",
		"code":       duplicateBotCode,
		"existingId": existing.ID,
	}
}
