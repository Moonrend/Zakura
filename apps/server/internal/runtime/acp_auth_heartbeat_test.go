// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestACPAuthHeartbeatRenewsAndCrashBoundsTakeover(t *testing.T) {
	d := testDeps(t)
	clock := newTestClock(d)
	first := &handler{deps: d, store: NewStore(d)}
	second := &handler{deps: d, store: NewStore(d)}
	key := acpProfileKey{"tenant", "space", "opencode"}
	ctx := context.Background()
	acquire, cancel := context.WithCancel(ctx)
	start := d.Clock()
	err := first.acquireInteractiveACPAuthLock(acquire, key.tenant, key.space, key.profile, "protocol", "first", 10*time.Minute)
	cancel() // the short HTTP acquisition context does not own the login
	if err != nil {
		t.Fatal(err)
	}
	expiry := func() int64 {
		t.Helper()
		var expires int64
		if err := d.DB.QueryRow(`SELECT expires_at FROM acp_profile_auth_locks WHERE token='first'`).Scan(&expires); err != nil {
			t.Fatal(err)
		}
		return expires
	}
	initial := expiry()
	if initial != start.Add(acpProtocolLockLease).UnixMilli() || acpProtocolLockLease >= acpInteractiveAuthLockWait {
		t.Fatalf("first lease outlives browser admission: %d", initial)
	}
	work, finish, err := first.watchACPAuthOwner(ctx, key, "first")
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	clock.advance(acpProtocolLockLease / 2)
	// Exercise the real renewal goroutine; no process-wide TTL overrides.
	deadline := time.Now().Add(acpProtocolLockLease)
	for expiry() == initial {
		if time.Now().After(deadline) || work.Err() != nil {
			t.Fatalf("owner stopped renewing after browser disconnected: %v", work.Err())
		}
		time.Sleep(20 * time.Millisecond)
	}
	clock.advance(acpProtocolLockLease / 2)
	claim := func() error {
		return second.acquireACPAuthLock(ctx, key.tenant, key.space, key.profile, "protocol", "second", time.Minute)
	}
	if err := claim(); !errors.Is(err, errACPAuthBusy) {
		t.Fatalf("stole a renewed lease: %v", err)
	}
	// Simulate server death, deliberately skipping DELETE.
	first.stopACPAuthHeartbeat(key.tenant, key.space, key.profile, "first")
	select {
	case <-work.Done():
		if !errors.Is(context.Cause(work), errACPAuthLockLost) {
			t.Fatalf("wrong writer stop cause: %v", context.Cause(work))
		}
	case <-time.After(time.Second):
		t.Fatal("loss of ownership did not stop remote work")
	}
	clock.advance(acpProtocolLockLease)
	if err := claim(); err != nil {
		t.Fatalf("takeover after one lease: %v", err)
	}
	if err := first.releaseACPAuthLock(ctx, key.tenant, key.space, key.profile, "first"); err != nil {
		t.Fatal(err)
	}
	if token, _ := authLockOwner(t, d, key.space, key.profile); token != "second" {
		t.Fatal("late release deleted replacement")
	}
}

func TestACPAuthHeartbeatPinsLegacyAndExplicitWriters(t *testing.T) {
	d := testDeps(t)
	clock := newTestClock(d)
	h := &handler{deps: d, store: NewStore(d)}
	rt := &acpLiveRuntime{tenantID: "tenant", spaceID: "space", profileID: "opencode", manager: &acpRuntimeManager{h: h}}
	key := rt.profileKey()
	ctx := context.Background()
	first, second := rt.workspaceContext(ctx), rt.workspaceContext(ctx)
	acquire := func(request context.Context, token string) {
		t.Helper()
		if err := h.acquireInteractiveACPAuthLock(request, key.tenant, key.space, key.profile, "protocol", token, time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	check := func(request context.Context, allowed bool) {
		t.Helper()
		work, finish, err := rt.credentialContext(request)
		if !allowed {
			if !errors.Is(err, errACPAuthLockLost) {
				t.Fatalf("unrelated writer admitted: %v", err)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		defer finish()
		if work.Err() != nil {
			t.Fatalf("acquisition timeout cancelled the owner: %v", work.Err())
		}
	}
	acquire(first, "first")
	check(first, true)
	check(second, false)
	worker, detach, err := h.watchACPAuthOwner(second, key, "first")
	if err != nil {
		t.Fatal(err)
	}
	defer detach()
	check(rt.workspaceContext(worker), true)
	sibling := &acpLiveRuntime{tenantID: key.tenant, spaceID: key.space, profileID: key.profile, manager: rt.manager}
	for _, request := range []context.Context{first, sibling.workspaceContext(worker)} {
		if _, _, err := sibling.credentialContext(request); !errors.Is(err, errACPAuthLockLost) {
			t.Fatalf("shared HOME allowed a different process to borrow this login: %v", err)
		}
	}
	clock.advance(acpProtocolLockLease + time.Millisecond)
	check(first, false) // expiry is checked even before the next heartbeat tick
	acquire(second, "second")
	check(first, false)
	check(worker, false)
	check(second, true)
}

func TestACPAuthHeartbeatMissingRowDoesNotClearUncertainWriter(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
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
	defer lease.release()
	if err := lease.bindSharedProfile(ctx, "codex"); err != nil {
		t.Fatal(err)
	}
	_ = lease.uncertain(errors.New("remote writer has not acknowledged shutdown"))
	if err := h.acquireACPTransientAuthLock(ctx, "tenant", space.ID, "codex", "protocol", "new", time.Minute); !errors.Is(err, errACPAuthReconcileRequired) {
		t.Fatalf("missing row let a second writer through: %v", err)
	}
}

func TestACPAuthHeartbeatOnlyStartupOwnerGetsLongWait(t *testing.T) {
	d := testDeps(t)
	h := &handler{deps: d, store: NewStore(d)}
	key := acpProfileKey{"tenant", "space", "opencode"}
	flight := &acpRuntimeStart{tenantID: key.tenant, spaceID: key.space, profileID: key.profile}
	h.acp = &acpRuntimeManager{h: h, starting: map[string]*acpRuntimeStart{"queued": flight}}
	ctx := context.Background()
	for _, starting := range []bool{false, true} {
		owner := ctx
		if starting {
			owner = context.WithValue(ctx, acpStartupKey{}, true)
		}
		token := d.NewID()
		if err := h.acquireACPAuthLock(owner, key.tenant, key.space, key.profile, "protocol", token, time.Minute); err != nil {
			t.Fatal(err)
		}
		wait, long := h.acpAuthLockTransient(ctx, key.tenant, key.space, key.profile)
		if wait != starting || long != starting {
			t.Fatalf("startup owner=%v: wait=%v long=%v", starting, wait, long)
		}
		if err := h.releaseACPAuthLock(ctx, key.tenant, key.space, key.profile, token); err != nil {
			t.Fatal(err)
		}
	}
}

func TestACPAuthHeartbeatFencesLateOwnerAndShutdown(t *testing.T) {
	d := testDeps(t)
	clock := newTestClock(d)
	service, shutdown := context.WithCancel(d.Context)
	defer shutdown()
	d.Context = service
	h := &handler{deps: d, store: NewStore(d)}
	ctx := context.Background()
	key := acpProfileKey{"tenant", "space", "codex"}
	acquire := func(token string) *acpAuthHeartbeat {
		t.Helper()
		if err := h.acquireACPAuthLock(ctx, key.tenant, key.space, key.profile, "protocol", token, time.Minute); err != nil {
			t.Fatal(err)
		}
		owner, ok := h.authOwners.Load(key)
		if !ok {
			t.Fatal("missing owner")
		}
		return owner.(*acpAuthHeartbeat)
	}
	joined := func(owner *acpAuthHeartbeat) {
		t.Helper()
		select {
		case <-owner.done:
		case <-time.After(time.Second):
			t.Fatalf("owner %s still renewing", owner.token)
		}
	}
	old := acquire("old")
	clock.advance(acpProtocolLockLease + time.Millisecond)
	next := acquire("next")
	joined(old)
	if err := h.releaseACPAuthLock(ctx, key.tenant, key.space, key.profile, "old"); err != nil {
		t.Fatal(err)
	}
	if next.ctx.Err() != nil {
		t.Fatal("stale release cancelled the new owner")
	}
	if _, _, err := h.watchACPAuthOwner(ctx, key, "old"); !errors.Is(err, errACPAuthLockLost) {
		t.Fatalf("stale token attached to replacement: %v", err)
	}
	if err := h.releaseACPAuthLock(ctx, key.tenant, key.space, key.profile, "next"); err != nil {
		t.Fatal(err)
	}
	joined(next)
	if err := h.renewACPAuthLock(ctx, key.tenant, key.space, key.profile, "next", time.Minute); !errors.Is(err, errACPAuthLockLost) {
		t.Fatalf("renewal resurrected a released row: %v", err)
	}
	last := acquire("last")
	shutdown()
	joined(last)
	if _, ok := h.authOwners.Load(key); ok {
		t.Fatal("shutdown retained a heartbeat")
	}
}
