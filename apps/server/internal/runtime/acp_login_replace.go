// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"time"

	"gorm.io/gorm"
)

// Explicit sign-ins share one cancellation slot per Space profile. Polling,
// account checks, chat starts and logout never supersede a sign-in.
type acpLoginOwner struct {
	key    acpProfileKey
	cancel context.CancelFunc
	done   chan struct{}
}

type acpLoginOwnerKey struct{}

func (reg *acpLoginRegistry) claim(ctx context.Context, key acpProfileKey, attach bool) (context.Context, func(), error) {
	reg.Lock()
	if err := ctx.Err(); err != nil {
		reg.Unlock()
		return nil, nil, err
	}
	previous := reg.owners[key]
	if attach && previous != nil {
		// An old ticket attaching late must never displace a newer start.
		reg.Unlock()
		return nil, nil, errACPAuthLockLost
	}
	ctx, cancel := context.WithCancel(ctx)
	owner := &acpLoginOwner{key: key, cancel: cancel, done: make(chan struct{})}
	if reg.owners == nil {
		reg.owners = make(map[acpProfileKey]*acpLoginOwner)
	}
	reg.owners[key] = owner
	reg.Unlock()
	finish := func() {
		cancel()
		reg.Lock()
		if reg.owners[key] == owner {
			delete(reg.owners, key)
		}
		close(owner.done)
		reg.Unlock()
	}
	if previous != nil {
		previous.cancel()
		// Give local cleanup a chance to release admission. A stalled runner
		// cannot hold up the next start indefinitely. The database transaction
		// below revokes the previous token even if the worker is still exiting.
		timer := time.NewTimer(3 * time.Second)
		defer timer.Stop()
		select {
		case <-previous.done:
		case <-timer.C:
		}
		if ctx.Err() != nil {
			finish()
			return nil, nil, ctx.Err()
		}
	}
	return context.WithValue(ctx, acpLoginOwnerKey{}, owner), finish, nil
}

func replacingACPLogin(ctx context.Context, key acpProfileKey) bool {
	owner, _ := ctx.Value(acpLoginOwnerKey{}).(*acpLoginOwner)
	return owner != nil && owner.key == key
}

func (h *handler) startProfileLogin(ctx context.Context, lease *workspaceLease, profile string) (context.Context, func(), error) {
	key := acpProfileKey{lease.Space.TenantID, lease.Space.ID, profile}
	ctx, finish, err := h.logins.claim(ctx, key, false)
	if err != nil {
		return nil, nil, err
	}
	if err := h.replaceACPLogin(ctx, lease, key); err != nil {
		finish()
		return nil, nil, err
	}
	return ctx, finish, nil
}

// A session may need to start its adapter before authenticate. Cancel the
// previous login first so its pending device code cannot block that startup.
func (h *handler) startSessionLogin(ctx context.Context, tenant, space, agent, sid string) (context.Context, func(), error) {
	sess, err := h.store.GetSession(ctx, tenant, agent, sid)
	var origin struct {
		Profile string `json:"acpProfileId"`
	}
	if err != nil || sess.Kind != "acp" || json.Unmarshal(sess.Origin, &origin) != nil || origin.Profile == "" {
		return nil, nil, ErrNotFound
	}
	if sess.ActiveRunID != nil {
		return nil, nil, errACPTurnRunning
	}
	lease, err := h.acquireSpaceInfrastructure(ctx, tenant, space)
	if err != nil {
		return nil, nil, err
	}
	defer lease.release()
	return h.startProfileLogin(ctx, lease, origin.Profile)
}

// Fence old callbacks in the same transaction as cancelling their challenges.
// Keep ordinary startup/turn locks and unrelated workspace operations intact.
func (h *handler) replaceACPLogin(ctx context.Context, lease *workspaceLease, key acpProfileKey) error {
	instance := ""
	if lease.Space.CurrentWorkspaceInstanceID != nil {
		instance = *lease.Space.CurrentWorkspaceInstanceID
	}
	generation := lease.Space.WorkspaceGeneration
	var oldToken string
	var cleanup bool
	err := lease.fenced(ctx, func(tx *gorm.DB) error {
		var rows []struct {
			Token      string `gorm:"column:token"`
			IntentJSON string `gorm:"column:intent_json"`
		}
		shared := tx.Table("computer_workspace_shared_leases").Where("tenant_id=? AND space_id=? AND operation='configuring' AND COALESCE(workspace_instance_id,'')=? AND workspace_generation=?", key.tenant, key.space, instance, generation)
		if err := shared.Select("token,intent_json").Find(&rows).Error; err != nil {
			return err
		}
		var activeProfile bool
		for _, row := range rows {
			var intent workspaceIntent
			if json.Unmarshal([]byte(row.IntentJSON), &intent) != nil || intent.SharedProfile != key.profile {
				continue
			}
			if !intent.Uncertain {
				activeProfile = true
				continue
			}
			if err := tx.Exec(`DELETE FROM computer_workspace_shared_leases WHERE tenant_id=? AND space_id=? AND token=? AND intent_json=?`, key.tenant, key.space, row.Token, row.IntentJSON).Error; err != nil {
				return err
			}
			cleanup = true
		}
		const scope = "tenant_id=? AND space_id=? AND profile_id=? AND workspace_instance_id=? AND workspace_generation=?"
		args := []any{key.tenant, key.space, key.profile, instance, generation}
		kinds := []string{"device", "terminal-pending", "terminal", "login"}
		if cleanup && !activeProfile {
			// Older servers used the protocol lock for interrupted sign-ins.
			kinds = append(kinds, "protocol")
		}
		if err := tx.Table("acp_profile_auth_locks").Select("token").Where(scope, args...).Where("kind IN ? OR expires_at<=?", kinds, h.store.now().UnixMilli()).Scan(&oldToken).Error; err != nil {
			return err
		}
		if oldToken != "" {
			if err := tx.Table("acp_profile_auth_locks").Where(scope, args...).Where("token=?", oldToken).Delete(map[string]any{}).Error; err != nil {
				return err
			}
		}
		return tx.Table(acpDeviceTable).Where(scope, args...).Where("status IN ?", []string{"starting", "pending", "polling", "persisting", "unknown"}).Updates(map[string]any{
			"status": "cancelled", "encrypted_payload": "", "user_code": "", "verification_uri": "", "error": "", "version": gorm.Expr("version+1"), "updated_at": runtimeTimeString(h.store.now()),
		}).Error
	})
	if err != nil {
		return err
	}
	if oldToken != "" {
		h.logins.stopDevicePoll(oldToken)
		h.stopACPAuthHeartbeat(key.tenant, key.space, key.profile, oldToken)
		acpTerminalAuthPending.Lock()
		delete(acpTerminalAuthPending.items, oldToken)
		acpTerminalAuthPending.Unlock()
	}
	if cleanup && h.acp != nil {
		h.acp.reconcileCleanupLater(map[acpProfileKey]bool{key: true})
	}
	return nil
}

func (h *handler) attachProfileLogin(ctx context.Context, ticket acpLoginTicket) (context.Context, func(), error) {
	key := acpProfileKey{ticket.Tenant, ticket.Space, ticket.Profile}
	ctx, finish, err := h.logins.claim(ctx, key, true)
	if err != nil {
		return nil, nil, err
	}
	// A newer login may have replaced the nonce between consume and upgrade.
	if err := h.renewACPAuthLock(ctx, key.tenant, key.space, key.profile, ticket.Nonce, acpLoginSessionLimit); err != nil {
		finish()
		return nil, nil, err
	}
	return ctx, finish, nil
}
