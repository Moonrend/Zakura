// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
)

var errACPPrivateCreateRequired = errors.New("请升级 Runner 后重试，当前节点不支持安全创建私有登录目录和凭据。")

// Only provider-issued lifetime and an unchanged, signed credential can skip
// the device challenge. A decoded JWT on disk is not an ownership signal.
func acpAccessExpiry(now time.Time, seconds int64, token string) int64 {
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

func (h *handler) reusableDeviceHome(ctx context.Context, target acpDeviceTarget, principal string, force bool) (bool, error) {
	b, err := h.lookupACPHome(ctx, target.runner, target.exec, target.setup, "user:"+principal, force)
	if err != nil {
		return false, err
	}
	if b.candidate || b.record.ExpiresAt <= h.store.now().Add(time.Minute).UnixMilli() {
		return false, nil
	}
	_, err = h.prepareACPFilesTracked(ctx, target.runner, target.exec, target.setup.ID, target.setup, "", acpManagedFS{binding: b, preflight: true})
	if errors.Is(err, errACPManagedConflict) {
		return false, nil
	}
	return err == nil, err
}

// A late RPC can only write to this attempt's never-reused, unpublished
// candidate. It cannot change either the old account or the database pointer.
func (h *handler) saveACPDeviceLogin(ctx context.Context, target acpDeviceTarget, a *acpDeviceAttempt, auth []byte, expires int64) error {
	b, err := h.lookupACPHome(ctx, target.runner, target.exec, target.setup, "user:"+a.PrincipalID, true)
	if err != nil {
		return err
	}
	_, err = h.prepareACPFilesTracked(ctx, target.runner, target.exec, target.setup.ID, target.setup, "", acpManagedFS{binding: b, login: true})
	if err != nil {
		return err
	}
	var ack struct {
		Created *bool
		Atomic  bool
		Mode    int
	}
	params := b.fs.params(b.fs.home + "/.codex/auth.json")
	params["base64"], params["mode"], params["atomic"] = base64.StdEncoding.EncodeToString(auth), 0600, true
	err = b.fs.call(ctx, "host.fs.privateCreate", params, &ack)
	if err == nil && ack.Created != nil && !*ack.Created {
		return b.fs.conflict(".codex/auth.json", "候选目录中出现了其他登录文件")
	}
	if err != nil || ack.Created == nil || !*ack.Created || !ack.Atomic || ack.Mode != 0600 {
		return errors.New("secure candidate write not confirmed")
	}
	digest, err := b.credential(ctx)
	if err != nil || digest != acpHomeMAC(h.deps.Secret, "credential", b.fs.scope, acpManagedDigest(auth)) {
		return errors.New("candidate credential not verified")
	}
	b.record.CredentialDigest, b.record.ExpiresAt = digest, expires
	if _, err = h.validateACPDeviceTarget(ctx, *a); err != nil {
		return err
	}
	if err = h.validateACPLoginPrincipal(ctx, b.actor, b.tenant, b.space); err != nil {
		return errACPAuthLockLost
	}
	if err = b.verify(ctx); err != nil {
		return err
	}
	// Publication, attempt settlement and exact-token release commit together.
	err = h.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if a.ExpiresAt <= runtimeTimeString(h.store.now()) {
			return errACPDeviceConflict
		}
		if err := b.publish(tx, a.ID, h.store.now()); err != nil {
			return err
		}
		res := tx.Table(acpDeviceTable).Where("id=? AND principal_id=? AND tenant_id=? AND space_id=? AND profile_id=? AND status='persisting' AND version=? AND isolated_save=1", a.ID, a.PrincipalID, a.TenantID, a.SpaceID, a.ProfileID, a.Version).Updates(map[string]any{"status": "succeeded", "error": "", "user_code": "", "verification_uri": "", "encrypted_payload": "", "version": a.Version + 1, "updated_at": runtimeTimeString(h.store.now())})
		if res.Error != nil || res.RowsAffected != 1 {
			return errACPDeviceConflict
		}
		res = tx.Exec("DELETE FROM acp_profile_auth_locks WHERE tenant_id=? AND space_id=? AND profile_id=? AND token=?", a.TenantID, a.SpaceID, a.ProfileID, a.ID)
		if res.Error != nil || res.RowsAffected != 1 {
			return errACPAuthLockLost
		}
		return nil
	})
	if err == nil {
		a.Status = "succeeded"
		a.Version++
		a.UserCode, a.VerificationURI, a.EncryptedPayload = "", "", ""
	}
	return err
}
