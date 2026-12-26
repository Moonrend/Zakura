// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
)

// testClock lets a test move the lock clock forward without sleeping.
type testClock struct{ now atomic.Int64 }

func newTestClock(d *appdeps.Dependencies) *testClock {
	c := &testClock{}
	c.now.Store(time.Now().UTC().UnixNano())
	d.Clock = func() time.Time { return time.Unix(0, c.now.Load()).UTC() }
	return c
}

func (c *testClock) advance(d time.Duration) { c.now.Add(int64(d)) }

func insertTestAuthLock(t *testing.T, d *appdeps.Dependencies, space, profile, token, kind string, expiresAt int64, instance string) {
	t.Helper()
	if _, err := d.DB.Exec(d.Rebind(`INSERT INTO acp_profile_auth_locks(tenant_id,space_id,profile_id,token,kind,expires_at,updated_at,node_id,computer_id,workspace_instance_id,workspace_generation) VALUES('tenant',?,?,?,?,?,?,'','',?,0)`), space, profile, token, kind, expiresAt, expiresAt, instance); err != nil {
		t.Fatal(err)
	}
}

func authLockOwner(t *testing.T, d *appdeps.Dependencies, space, profile string) (string, string) {
	t.Helper()
	var token, kind string
	if err := d.DB.QueryRow(d.Rebind(`SELECT token,kind FROM acp_profile_auth_locks WHERE tenant_id='tenant' AND space_id=? AND profile_id=?`), space, profile).Scan(&token, &kind); err != nil {
		t.Fatal(err)
	}
	return token, kind
}

func TestACPAuthLockTakesOverExpiredLocksOfEveryKind(t *testing.T) {
	d := testDeps(t)
	clock := newTestClock(d)
	h := &handler{deps: d, store: NewStore(d)}
	ctx := context.Background()
	now := h.store.now().UnixMilli()
	for _, kind := range []string{"protocol", "terminal-pending", "device"} {
		space := "space-" + kind
		insertTestAuthLock(t, d, space, "opencode", "stale-"+kind, kind, now-1000, "")
		if err := h.acquireACPAuthLock(ctx, "tenant", space, "opencode", "protocol", "fresh-"+kind, time.Minute); err != nil {
			t.Fatalf("expired %s lock was not taken over: %v", kind, err)
		}
		if token, _ := authLockOwner(t, d, space, "opencode"); token != "fresh-"+kind {
			t.Fatalf("expired %s lock owner = %s", kind, token)
		}
		if err := h.renewACPAuthLock(ctx, "tenant", space, "opencode", "stale-"+kind, time.Minute); !errors.Is(err, errACPAuthLockLost) {
			t.Fatalf("stale %s owner renewed after takeover: %v", kind, err)
		}
		if err := h.releaseACPAuthLock(ctx, "tenant", space, "opencode", "stale-"+kind); err != nil {
			t.Fatal(err)
		}
		if token, _ := authLockOwner(t, d, space, "opencode"); token != "fresh-"+kind {
			t.Fatalf("stale %s release removed the new owner", kind)
		}
	}
	// Expiry is evaluated against the lock clock, not wall time.
	clock.advance(2 * time.Minute)
	if err := h.acquireACPAuthLock(ctx, "tenant", "space-protocol", "opencode", "device", "after-ttl", time.Minute); err != nil {
		t.Fatalf("lock that expired by clock was not taken over: %v", err)
	}
}

// Mirrors the hk1 row: opencode/protocol, expired, no device attempts.
func TestACPTransientAuthLockRecoversExpiredProtocolLock(t *testing.T) {
	d := testDeps(t)
	h := &handler{deps: d, store: NewStore(d)}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	insertTestAuthLock(t, d, "space", "opencode", "abandoned", "protocol", h.store.now().Add(-7*24*time.Hour).UnixMilli(), "")
	if err := h.acquireACPTransientAuthLock(ctx, "tenant", "space", "opencode", "protocol", "next", time.Minute); err != nil {
		t.Fatalf("expired protocol lock blocked authentication: %v", err)
	}
}

func TestACPAuthLockKeepsActiveLocksExclusive(t *testing.T) {
	d := testDeps(t)
	h := &handler{deps: d, store: NewStore(d)}
	ctx := context.Background()
	future := h.store.now().Add(time.Minute).UnixMilli()
	for _, kind := range []string{"protocol", "terminal", "terminal-pending", "device", "recovering"} {
		space := "space-" + kind
		insertTestAuthLock(t, d, space, "opencode", "owner", kind, future, "")
		err := h.acquireACPAuthLock(ctx, "tenant", space, "opencode", "protocol", "intruder", time.Minute)
		if !errors.Is(err, errACPAuthBusy) || errors.Is(err, errACPAuthReconcileRequired) {
			t.Fatalf("active %s lock: got %v, want plain busy", kind, err)
		}
		if token, _ := authLockOwner(t, d, space, "opencode"); token != "owner" {
			t.Fatalf("active %s lock was replaced by %s", kind, token)
		}
	}
}

func TestACPAuthLockDoesNotTakeOverQuarantinedOrMismatchedLocks(t *testing.T) {
	d := testDeps(t)
	h := &handler{deps: d, store: NewStore(d)}
	ctx := context.Background()
	past := h.store.now().Add(-time.Minute).UnixMilli()

	// An administrator reconciliation owns 'recovering' even after expiry, and
	// an activated interactive login may outlive its lock.
	for _, kind := range []string{"recovering", "terminal"} {
		insertTestAuthLock(t, d, kind, "opencode", "owner", kind, past, "")
		if err := h.acquireACPAuthLock(ctx, "tenant", kind, "opencode", "protocol", "x", time.Minute); !errors.Is(err, errACPAuthReconcileRequired) {
			t.Fatalf("expired %s lock: %v", kind, err)
		}
	}

	// A lock from a different workspace instance stays isolated.
	insertTestAuthLock(t, d, "mismatch", "opencode", "old", "protocol", past, "instance-old")
	if err := h.acquireACPAuthLock(ctx, "tenant", "mismatch", "opencode", "protocol", "x", time.Minute); !errors.Is(err, errACPAuthBusy) {
		t.Fatalf("mismatched instance lock: %v", err)
	}
	if token, _ := authLockOwner(t, d, "mismatch", "opencode"); token != "old" {
		t.Fatal("mismatched instance lock was replaced")
	}

	// A device attempt with an unknown outcome still fences the profile.
	insertTestAuthLock(t, d, "device-unknown", "opencode", "stale", "protocol", past, "")
	if err := d.Gorm.Table(acpDeviceTable).Create(&acpDeviceAttempt{ID: "attempt", TenantID: "tenant", SpaceID: "device-unknown", ProfileID: "opencode", PrincipalID: "user", Status: "unknown", Version: 1, ExpiresAt: "later", NextPollAt: "later", CreatedAt: "before", UpdatedAt: "before"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := h.acquireACPAuthLock(ctx, "tenant", "device-unknown", "opencode", "protocol", "x", time.Minute); !errors.Is(err, errACPAuthBusy) {
		t.Fatalf("unknown device attempt: %v", err)
	}
}

func TestACPAuthLockKeepsUncertainProtocolLockAfterExpiry(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	clock := newTestClock(d)
	h := &handler{deps: d, store: NewStore(d)}
	ctx := context.Background()
	space, err := h.store.CreateSpace(ctx, "tenant", Space{Name: "S", WorkspaceKind: "host"})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := h.acquireSpaceInfrastructure(ctx, "tenant", space.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.acquireACPAuthLock(ctx, "tenant", space.ID, "opencode", "protocol", "uncertain", time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := lease.bindSharedProfile(ctx, "opencode"); err != nil {
		t.Fatal(err)
	}
	_ = lease.uncertain(errors.New("authenticate RPC timed out"))
	lease.release()
	clock.advance(workspaceLeaseDuration + time.Minute)

	start := time.Now()
	err = h.acquireACPTransientAuthLock(ctx, "tenant", space.ID, "opencode", "protocol", "next", time.Minute)
	if !errors.Is(err, errACPAuthReconcileRequired) || !errors.Is(err, errACPAuthBusy) {
		t.Fatalf("uncertain expired lock: got %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("uncertain lock should fail fast, took %v", time.Since(start))
	}
	if token, _ := authLockOwner(t, d, space.ID, "opencode"); token != "uncertain" {
		t.Fatal("uncertain lock was taken over")
	}
	// Other profiles in the Space are unaffected.
	if err := h.acquireACPAuthLock(ctx, "tenant", space.ID, "codex", "protocol", "other", time.Minute); err != nil {
		t.Fatalf("other profile blocked: %v", err)
	}
}

// A server that crashes or restarts never runs its release. Once the TTL
// passes, a new server instance must recover the profile without an operator.
func TestACPAuthLockRecoversAfterHolderCrash(t *testing.T) {
	d := testDeps(t)
	clock := newTestClock(d)
	ctx := context.Background()
	crashed := &handler{deps: d, store: NewStore(d)}
	if err := crashed.acquireACPTransientAuthLock(ctx, "tenant", "space", "opencode", "protocol", "crashed", 3*time.Minute); err != nil {
		t.Fatal(err)
	}
	restarted := &handler{deps: d, store: NewStore(d)}
	start := time.Now()
	if err := restarted.acquireACPTransientAuthLock(ctx, "tenant", "space", "opencode", "protocol", "early", time.Minute); !errors.Is(err, errACPAuthBusy) || errors.Is(err, errACPAuthReconcileRequired) {
		t.Fatalf("lock taken before TTL: %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("busy lock without in-flight work should fail fast, took %v", time.Since(start))
	}
	clock.advance(3*time.Minute + time.Millisecond)
	if err := restarted.acquireACPTransientAuthLock(ctx, "tenant", "space", "opencode", "protocol", "recovered", time.Minute); err != nil {
		t.Fatalf("lock not recovered after holder crash: %v", err)
	}
	if err := crashed.renewACPAuthLock(ctx, "tenant", "space", "opencode", "crashed", time.Minute); !errors.Is(err, errACPAuthLockLost) {
		t.Fatalf("crashed holder resurrected: %v", err)
	}
}

func runConcurrentExpiredTakeover(t *testing.T, d *appdeps.Dependencies, space string) {
	t.Helper()
	ctx := context.Background()
	insertTestAuthLock(t, d, space, "opencode", "stale", "protocol", d.Clock().Add(-time.Minute).UnixMilli(), "")
	const contenders = 16
	var wg sync.WaitGroup
	var won atomic.Int32
	errs := make(chan error, contenders)
	start := make(chan struct{})
	for i := range contenders {
		h := &handler{deps: d, store: NewStore(d)}
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			err := h.acquireACPAuthLock(ctx, "tenant", space, "opencode", "protocol", fmt.Sprintf("c-%d", i), time.Minute)
			switch {
			case err == nil:
				won.Add(1)
			case !errors.Is(err, errACPAuthBusy):
				errs <- err
			}
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("unexpected contender error: %v", err)
	}
	if won.Load() != 1 {
		t.Fatalf("%d contenders took over one expired lock", won.Load())
	}
}

func TestACPAuthLockConcurrentExpiredTakeoverHasOneWinner(t *testing.T) {
	runConcurrentExpiredTakeover(t, testDeps(t), "space")
}
