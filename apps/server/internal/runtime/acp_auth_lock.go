// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/workspaces"
	"gorm.io/gorm"
)

var errACPAuthBusy = errors.New("another profile authentication is active")
var errACPAuthLockLost = errors.New("profile authentication lock expired or was replaced")

// errACPAuthReconcileRequired keeps the errACPAuthBusy prefix that callers and
// the web client match, but tells the operator that waiting will not help.
var errACPAuthReconcileRequired = fmt.Errorf("%w: an expired authentication has an unconfirmed outcome; reconcile profile authentication", errACPAuthBusy)

// Protocol locks are owner leases. The row stays valid for one lease past the
// holder's last heartbeat, and the holder renews it until it releases the
// lock, loses it, or reaches the TTL it asked for. A crashed or restarted
// server stops renewing, so its lock lapses within one lease instead of
// blocking the profile for the whole TTL. A holder that deliberately retains
// an uncertain lock keeps renewing it until its TTL, as before.
// Shorter than both the default transient wait and the browser handshake.
const acpProtocolLockLease = 12 * time.Second

// A legacy authenticate/logout call receives a workspace context rather than
// an explicit token. Its identity must survive the shorter acquisition timeout
// but must never allow a stale call to attach to a replacement owner.
type acpAuthScopeKey struct{}
type acpWatchedOwnerKey struct{}
type acpAuthScope struct{ runtime *acpLiveRuntime }

type acpAuthHeartbeat struct {
	token      string
	scope      *acpAuthScope
	startup    bool
	validUntil atomic.Int64 // last confirmed database expiry, in milliseconds
	ctx        context.Context
	stop       context.CancelFunc
	done       chan struct{}
}

// Do not parent this to the acquisition context: the browser wait can end
// before the credential RPC has even started. The original TTL is a hard cap.
func (h *handler) holdACPAuthLock(request context.Context, key acpProfileKey, token string, now int64, ttl time.Duration) error {
	ctx, stop := context.WithTimeout(h.deps.RunContext(), ttl)
	scope, _ := request.Value(acpAuthScopeKey{}).(*acpAuthScope)
	owner := &acpAuthHeartbeat{token: token, scope: scope, startup: request.Value(acpStartupKey{}) != nil, ctx: ctx, stop: stop, done: make(chan struct{})}
	deadline := now + ttl.Milliseconds()
	owner.validUntil.Store(min(deadline, now+acpProtocolLockLease.Milliseconds()))
	// A delayed return from COMMIT must not evict a newer local owner. Check
	// expiry between observing the old pointer and publishing its replacement.
	for {
		previous, found := h.authOwners.Load(key)
		if ctx.Err() != nil || h.store.now().UnixMilli() >= owner.validUntil.Load() {
			stop()
			return errACPAuthLockLost
		}
		if !found {
			if _, loaded := h.authOwners.LoadOrStore(key, owner); !loaded {
				break
			}
		} else if h.authOwners.CompareAndSwap(key, previous, owner) {
			previous.(*acpAuthHeartbeat).stop()
			break
		}
	}
	// A stalled database call must not keep a remote writer alive after
	// the last confirmed lease. Only a successful renewal resets this timer.
	remaining := func() time.Duration {
		return time.UnixMilli(owner.validUntil.Load()).Sub(h.store.now())
	}
	expire := time.AfterFunc(remaining(), stop)
	go func() {
		defer close(owner.done)
		defer h.authOwners.CompareAndDelete(key, owner)
		defer stop()
		defer expire.Stop()
		const every = acpProtocolLockLease / 3
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			at := h.store.now().UnixMilli()
			validUntil := owner.validUntil.Load()
			if at >= validUntil {
				return
			}
			if validUntil == deadline {
				continue
			}
			until := min(deadline, at+acpProtocolLockLease.Milliseconds())
			renewCtx, cancel := context.WithTimeout(ctx, every/2)
			err := h.renewACPAuthLockUntil(renewCtx, key, token, until)
			cancel()
			if err == nil {
				owner.validUntil.Store(until)
				expire.Reset(remaining())
			} else if errors.Is(err, errACPAuthLockLost) || h.store.now().Add(every).UnixMilli() >= validUntil {
				// Fail closed before the last confirmed lease expires. A single
				// transient error leaves time for one more renewal attempt.
				return
			}
		}
	}()
	return nil
}

// Tie remote work to the lease, not the other way around. Losing ownership
// aborts the RPC through its normal unknown-effect / quarantine path.
func (h *handler) watchACPAuthOwner(ctx context.Context, key acpProfileKey, token string) (context.Context, func(), error) {
	value, ok := h.authOwners.Load(key)
	if !ok {
		return nil, nil, errACPAuthLockLost
	}
	owner := value.(*acpAuthHeartbeat)
	if owner.ctx.Err() != nil || h.store.now().UnixMilli() >= owner.validUntil.Load() {
		return nil, nil, errACPAuthLockLost
	}
	scope, _ := ctx.Value(acpAuthScopeKey{}).(*acpAuthScope)
	if scope != nil && owner.scope != nil && scope.runtime != owner.scope.runtime {
		return nil, nil, errACPAuthLockLost
	}
	if pinned, ok := ctx.Value(acpWatchedOwnerKey{}).(*acpAuthHeartbeat); ok && token == "" {
		// A worker already pinned its exact token. Never rebind a stale
		// worker, even if a fresh workspace scope was layered over it.
		if pinned != owner {
			return nil, nil, errACPAuthLockLost
		}
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		return ctx, func() {}, nil
	}
	if token == "" {
		if scope == nil || scope != owner.scope {
			return nil, nil, errACPAuthLockLost
		}
	} else if token != owner.token {
		return nil, nil, errACPAuthLockLost
	}
	work, cancel := context.WithCancelCause(ctx)
	detach := context.AfterFunc(owner.ctx, func() { cancel(errACPAuthLockLost) })
	work = context.WithValue(work, acpWatchedOwnerKey{}, owner)
	return work, func() { detach(); cancel(nil) }, nil
}

// Workspace-bound authentication is entered only after taking the durable
// lock. Pin that owner before draining siblings, not after their cleanup.
func (rt *acpLiveRuntime) credentialContext(ctx context.Context) (context.Context, func(), error) {
	if ctx.Value(workspaceRequestTargetKey{}) == nil {
		// Direct, non-workspace protocol clients have no durable writer claim.
		return ctx, func() {}, nil
	}
	scope, _ := ctx.Value(acpAuthScopeKey{}).(*acpAuthScope)
	if scope == nil || scope.runtime != rt {
		return nil, nil, errACPAuthLockLost
	}
	return rt.manager.h.watchACPAuthOwner(ctx, rt.profileKey(), "")
}

func (h *handler) stopACPAuthHeartbeat(tenant, space, profile, token string) {
	key := acpProfileKey{tenant, space, profile}
	if value, ok := h.authOwners.Load(key); ok {
		owner := value.(*acpAuthHeartbeat)
		if owner.token == token && h.authOwners.CompareAndDelete(key, owner) {
			owner.stop()
		}
	}
}

// acpProfileAuthQuarantined reports whether an earlier operation on this
// profile retained an uncertain workspace intent. Such a lock is evidence for
// explicit reconciliation and must not be taken over just because it expired.
func acpProfileAuthQuarantined(tx *gorm.DB, tenant, space, profile string) (bool, error) {
	for _, table := range []string{"computer_workspace_shared_leases", "computer_workspace_leases"} {
		var intents []string
		if err := tx.Table(table).Where("tenant_id=? AND space_id=?", tenant, space).Pluck("intent_json", &intents).Error; err != nil {
			return false, err
		}
		for _, raw := range intents {
			var intent workspaceIntent
			if json.Unmarshal([]byte(raw), &intent) != nil {
				// An unreadable intent cannot prove the profile is clean.
				return true, nil
			}
			if intent.SharedProfile == profile && intent.Uncertain {
				return true, nil
			}
		}
	}
	return false, nil
}

func (h *handler) acquireACPTransientAuthLock(ctx context.Context, tenant, space, profile, kind, token string, ttl time.Duration, targets ...*resolvedExecution) error {
	defer acpPhase(ctx, "profile.lock")()
	const retryInterval = 150 * time.Millisecond
	const defaultMaxWait = 15 * time.Second
	const inFlightStartMaxWait = 2 * time.Minute
	started := time.Now()
	settledDevice := false
	for {
		// Subscribe before attempting the database lock to avoid a lost wakeup.
		var changed <-chan struct{}
		if h.acp != nil {
			h.acp.mu.Lock()
			if h.acp.authChanged == nil {
				h.acp.authChanged = make(chan struct{})
			}
			changed = h.acp.authChanged
			h.acp.mu.Unlock()
		}
		err := h.acquireACPAuthLock(ctx, tenant, space, profile, kind, token, ttl, targets...)
		if errors.Is(err, errACPProfileQuarantined) && h.acp != nil {
			// Confirm the earlier cleanup in the background; a retry then works.
			h.acp.reconcileCleanupLater(map[acpProfileKey]bool{{tenant, space, profile}: true})
		}
		if !errors.Is(err, errACPAuthBusy) || errors.Is(err, errACPAuthReconcileRequired) {
			return err
		}
		if !settledDevice {
			settledDevice = true
			if h.settlePendingACPDeviceAttempt(ctx, tenant, space, profile, targets...) {
				continue
			}
		}
		transient, inFlightStart := h.acpAuthLockTransient(ctx, tenant, space, profile)
		if !transient {
			return err
		}
		maxWait := defaultMaxWait
		if inFlightStart {
			maxWait = inFlightStartMaxWait
		}
		remaining := maxWait - time.Since(started)
		if remaining <= 0 {
			return err
		}
		wait := retryInterval
		if remaining < wait {
			wait = remaining
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-changed:
			timer.Stop()
		case <-timer.C:
		}
	}
}

// The wait budget is fixed at admission; a live owner's heartbeats cannot
// extend it indefinitely. Both budgets cover a full orphaned protocol lease.
func (h *handler) acpAuthLockTransient(ctx context.Context, tenant, space, profile string) (bool, bool) {
	now := h.store.now().UnixMilli()
	var lock struct {
		Token     string `gorm:"column:token"`
		Kind      string `gorm:"column:kind"`
		ExpiresAt int64  `gorm:"column:expires_at"`
	}
	if err := h.deps.Gorm.WithContext(ctx).Table("acp_profile_auth_locks").Select("token,kind,expires_at").Where("tenant_id=? AND space_id=? AND profile_id=?", tenant, space, profile).Take(&lock).Error; err != nil {
		return errors.Is(err, gorm.ErrRecordNotFound), false
	}
	if lock.Kind != "protocol" || lock.ExpiresAt <= now {
		return false, false
	}
	var quarantined int64
	if err := h.deps.Gorm.WithContext(ctx).Table(acpDeviceTable).Where("tenant_id=? AND space_id=? AND profile_id=? AND status IN ?", tenant, space, profile, []string{"unknown", "persisting"}).Count(&quarantined).Error; err != nil || quarantined != 0 {
		return false, false
	}
	var sharedRows []struct {
		Operation  string `gorm:"column:operation"`
		IntentJSON string `gorm:"column:intent_json"`
		ExpiresAt  int64  `gorm:"column:expires_at"`
	}
	if err := h.deps.Gorm.WithContext(ctx).Table("computer_workspace_shared_leases").Select("operation,intent_json,expires_at").Where("tenant_id=? AND space_id=?", tenant, space).Find(&sharedRows).Error; err != nil {
		return false, false
	}
	hasActiveShared := false
	for _, row := range sharedRows {
		var intent workspaceIntent
		if json.Unmarshal([]byte(row.IntentJSON), &intent) != nil || intent.SharedProfile != profile {
			continue
		}
		if intent.Uncertain {
			return false, false
		}
		if row.Operation == "configuring" && row.ExpiresAt > now {
			hasActiveShared = true
		}
	}
	// A waiting start is itself in m.starting. Only the actual holder of
	// this row can justify the longer startup budget, never a waiter.
	if value, ok := h.authOwners.Load(acpProfileKey{tenant, space, profile}); ok {
		owner := value.(*acpAuthHeartbeat)
		if owner.startup && owner.token == lock.Token && owner.ctx.Err() == nil {
			return true, true
		}
	}
	return hasActiveShared, false
}

func (h *handler) settlePendingACPDeviceAttempt(ctx context.Context, tenant, space, profile string, targets ...*resolvedExecution) bool {
	if acpAdapterID(profile) != "codex" {
		return false
	}
	instance := ""
	var generation int64
	if len(targets) > 0 && targets[0] != nil && targets[0].workspace != nil {
		instance, generation = targets[0].workspace.Target.InstanceID, targets[0].workspace.Target.Generation
	}
	var lock struct {
		Token               string `gorm:"column:token"`
		Kind                string `gorm:"column:kind"`
		WorkspaceInstanceID string `gorm:"column:workspace_instance_id"`
		WorkspaceGeneration int64  `gorm:"column:workspace_generation"`
	}
	if err := h.deps.Gorm.WithContext(ctx).Table("acp_profile_auth_locks").Select("token,kind,workspace_instance_id,workspace_generation").Where("tenant_id=? AND space_id=? AND profile_id=?", tenant, space, profile).Take(&lock).Error; err != nil {
		return false
	}
	if lock.Kind != "device" || lock.Token == "" || lock.WorkspaceInstanceID != instance || lock.WorkspaceGeneration != generation {
		return false
	}
	var attempt acpDeviceAttempt
	if err := h.deps.Gorm.WithContext(ctx).Table(acpDeviceTable).Where("id=? AND tenant_id=? AND space_id=? AND profile_id=?", lock.Token, tenant, space, profile).Take(&attempt).Error; err != nil {
		return false
	}
	if !acpDeviceActive(attempt.Status) || attempt.PrincipalID == "" {
		return false
	}
	settled, err := h.pollACPDeviceAttempt(ctx, attempt.PrincipalID, tenant, space, profile, attempt.ID)
	if err != nil {
		return false
	}
	return settled.Status != "pending" && settled.Status != "unknown"
}

func (h *handler) acquireACPAuthLock(ctx context.Context, tenant, space, profile, kind, token string, ttl time.Duration, targets ...*resolvedExecution) error {
	if tenant == "" || space == "" || profile == "" || kind == "" || token == "" || ttl <= 0 || ttl > time.Hour {
		return errors.New("invalid profile authentication lock")
	}
	node, computer := "", ""
	if len(targets) > 0 && targets[0] != nil {
		target := targets[0]
		if target.spaceID != space || target.computer.TenantID != tenant || target.nodeID == "" || target.computer.ID == "" {
			return errors.New("invalid profile authentication target")
		}
		node, computer = target.nodeID, target.computer.ID
	}
	instance := ""
	var generation int64
	if len(targets) > 0 && targets[0] != nil && targets[0].workspace != nil {
		instance, generation = targets[0].workspace.Target.InstanceID, targets[0].workspace.Target.Generation
	}
	var now int64
	lease := ttl
	if kind == "protocol" && lease > acpProtocolLockLease {
		lease = acpProtocolLockLease
	}
	err := h.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if instance != "" {
			if err := lockWorkspaceInstance(tx, tenant, space, &instance, generation); err != nil {
				return err
			}
		} else {
			// Legacy fixtures may not have a Space. Real Spaces are locked against
			// adoption so an unbound authentication cannot start on a managed disk.
			if err := tx.Exec(`UPDATE spaces SET workspace_generation=workspace_generation WHERE tenant_id=? AND id=?`, tenant, space).Error; err != nil {
				return err
			}
			var managed int64
			if err := tx.Table("spaces").Where("tenant_id=? AND id=? AND workspace_generation<>0", tenant, space).Count(&managed).Error; err != nil {
				return err
			}
			if managed != 0 {
				return workspaces.ErrTargetRevoked
			}
		}
		// Time spent acquiring a workspace row lock must not eat the lease.
		now = h.store.now().UnixMilli()
		// An expired lock is abandoned once its holder can no longer renew it
		// (crash, restart, cancelled cleanup). Takeover is allowed for
		// terminal-pending/device and, unless the profile carries an uncertain
		// intent, for server-side protocol locks. Activated 'terminal' logins may
		// still have a live interactive process and 'recovering' belongs to an
		// administrator reconciliation; both keep requiring reconciliation.
		// Workspace instance/generation must match, and active locks
		// (expires_at>now) stay mutually exclusive through the conflict clause.
		quarantined, err := acpProfileAuthQuarantined(tx, tenant, space, profile)
		if err != nil {
			return err
		}
		if quarantined {
			// Losing the response to DELETE can leave just the uncertain intent.
			// Even a fresh INSERT must not bypass that writer fence.
			return errACPProfileQuarantined
		}
		result := tx.Exec(`INSERT INTO acp_profile_auth_locks(tenant_id,space_id,profile_id,token,kind,expires_at,updated_at,node_id,computer_id,workspace_instance_id,workspace_generation)
			SELECT ?,?,?,?,?,?,?,?,?,?,? WHERE NOT EXISTS (SELECT 1 FROM acp_device_auth_attempts WHERE tenant_id=? AND space_id=? AND profile_id=? AND status IN ('unknown','persisting'))
			ON CONFLICT(tenant_id,space_id,profile_id) DO UPDATE SET token=excluded.token,kind=excluded.kind,expires_at=excluded.expires_at,updated_at=excluded.updated_at,node_id=excluded.node_id,computer_id=excluded.computer_id,workspace_instance_id=excluded.workspace_instance_id,workspace_generation=excluded.workspace_generation
			WHERE acp_profile_auth_locks.expires_at<=? AND acp_profile_auth_locks.kind IN ('terminal-pending','device','protocol')
			AND acp_profile_auth_locks.workspace_instance_id=excluded.workspace_instance_id AND acp_profile_auth_locks.workspace_generation=excluded.workspace_generation`,
			tenant, space, profile, token, kind, now+lease.Milliseconds(), now, node, computer, instance, generation, tenant, space, profile, now)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			var expired int64
			if err := tx.Table("acp_profile_auth_locks").Where("tenant_id=? AND space_id=? AND profile_id=? AND expires_at<=?", tenant, space, profile, now).Count(&expired).Error; err == nil && expired != 0 {
				return errACPAuthReconcileRequired
			}
			return errACPAuthBusy
		}
		return nil
	})
	if err == nil && kind == "protocol" {
		return h.holdACPAuthLock(ctx, acpProfileKey{tenant, space, profile}, token, now, ttl)
	}
	return err
}

func (h *handler) activateACPTerminalAuthLock(ctx context.Context, tenant, space, profile, token string) error {
	now := h.store.now().UnixMilli()
	result, err := h.deps.DB.ExecContext(ctx, h.deps.Rebind(`UPDATE acp_profile_auth_locks SET kind='terminal',expires_at=?,updated_at=? WHERE tenant_id=? AND space_id=? AND profile_id=? AND token=? AND kind='terminal-pending' AND expires_at>?`), now+acpLoginSessionLimit.Milliseconds(), now, tenant, space, profile, token, now)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return errACPAuthLockLost
	}
	return nil
}

func (h *handler) renewACPAuthLock(ctx context.Context, tenant, space, profile, token string, ttl time.Duration) error {
	if ttl <= 0 || ttl > time.Hour {
		return errors.New("invalid profile authentication lock duration")
	}
	return h.renewACPAuthLockUntil(ctx, acpProfileKey{tenant, space, profile}, token, h.store.now().Add(ttl).UnixMilli())
}

func (h *handler) renewACPAuthLockUntil(ctx context.Context, key acpProfileKey, token string, until int64) error {
	now := h.store.now().UnixMilli()
	if until <= now {
		return errACPAuthLockLost
	}
	result, err := h.deps.DB.ExecContext(ctx, h.deps.Rebind(`UPDATE acp_profile_auth_locks SET expires_at=?,updated_at=? WHERE tenant_id=? AND space_id=? AND profile_id=? AND token=? AND expires_at>?`), until, now, key.tenant, key.space, key.profile, token, now)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return errACPAuthLockLost
	}
	return nil
}

func (h *handler) releaseACPAuthLock(ctx context.Context, tenant, space, profile, token string) error {
	h.stopACPAuthHeartbeat(tenant, space, profile, token)
	_, err := h.deps.DB.ExecContext(ctx, h.deps.Rebind(`DELETE FROM acp_profile_auth_locks WHERE tenant_id=? AND space_id=? AND profile_id=? AND token=?`), tenant, space, profile, token)
	if err == nil && h.acp != nil {
		h.acp.mu.Lock()
		if h.acp.authChanged != nil {
			close(h.acp.authChanged)
			h.acp.authChanged = nil
		}
		h.acp.mu.Unlock()
	}
	return err
}
