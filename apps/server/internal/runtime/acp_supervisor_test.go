// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func ensureSupervisorRuntime(t *testing.T, m *acpRuntimeManager, agent Agent, session Session) *acpLiveRuntime {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	rt, err := m.ensure(ctx, "tenant", agent.ID, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

func awaitACPShutdown(t *testing.T, rt *acpLiveRuntime) {
	t.Helper()
	select {
	case <-rt.done:
		if err := rt.close(nil); err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("runtime was not retired")
	}
}

func TestACPSupervisorIdleNonWarmWithoutActor(t *testing.T) {
	for _, auth := range []bool{false, true} {
		name := "resumable"
		if auth {
			name = "auth_required"
		}
		t.Run(name, func(t *testing.T) {
			fake := &fakeACPAdapter{requireAuth: auth}
			m, a, s := acpAuthHarness(t, fake)
			m.h.acp = m
			m.warm.liveTTL = 100 * time.Millisecond
			rt := ensureSupervisorRuntime(t, m, a, s)
			if rt.shell != nil || rt.mcpActor != nil || !rt.beginOperation() {
				t.Fatal("expected a leased non-warm process with no actor")
			}
			select {
			case <-rt.done:
				t.Fatal("idle reaper interrupted an operation")
			case <-time.After(2 * m.warm.liveTTL):
			}
			rt.mu.Lock()
			old := rt.idleTimer
			rt.mu.Unlock()
			rt.endOperation()
			if rt.canReap(old) {
				t.Fatal("stale idle timer can close a new lease")
			}
			awaitACPShutdown(t, rt)
			state, err := m.snapshot(context.Background(), "tenant", a.ID, s.ID)
			if err != nil || state["state"] != "closed" || fake.loadCount() != 0 {
				t.Fatalf("observation restarted adapter: %#v %v", state, err)
			}
			if next := ensureSupervisorRuntime(t, m, a, s); next == rt || !auth && fake.loadCount() != 1 {
				t.Fatal("lease did not replace the idle generation and restore its session")
			}
		})
	}
}

func TestACPSupervisorDrainAtomicAndScoped(t *testing.T) {
	m, a, s := acpAuthHarness(t, &fakeACPAdapter{})
	ctx := context.Background()
	other, err := m.h.store.CreateSession(ctx, "tenant", "", a.ID, Session{Kind: "acp", Origin: s.Origin})
	if err != nil {
		t.Fatal(err)
	}
	idle := ensureSupervisorRuntime(t, m, a, s)
	busy := ensureSupervisorRuntime(t, m, a, other)
	if !busy.beginOperation() {
		t.Fatal("cannot acquire operation")
	}
	if _, err := m.drainProfile(ctx, "tenant", a.SpaceID, "codex", nil); !errors.Is(err, errACPCredentialBusy) || !errors.Is(err, errACPRuntimeBusy) {
		t.Fatalf("drain must fail fast while any sibling is leased: %v", err)
	}
	if idle.retired.Load() || idle.isClosed() || busy.retired.Load() || busy.isClosed() {
		t.Fatal("a failed drain partially retired the profile")
	}
	busy.endOperation()
	// A form can still be awaiting a response after its callback returns.
	idle.mu.Lock()
	idle.inbound["form"] = acpInbound{method: "elicitation/create"}
	idle.mu.Unlock()
	if _, err := m.drainProfile(ctx, "tenant", a.SpaceID, "codex", nil); !errors.Is(err, errACPCredentialBusy) {
		t.Fatalf("drained a pending form: %v", err)
	}
	if err := idle.logout(ctx); !errors.Is(err, errACPCredentialBusy) || busy.retired.Load() {
		t.Fatalf("credential change ignored a form on its own process: %v", err)
	}
	idle.mu.Lock()
	delete(idle.inbound, "form")
	idle.terminals["still-open"] = &acpTerminal{done: make(chan struct{})}
	idle.mu.Unlock()
	_, terminalErr := m.drainProfile(ctx, "tenant", a.SpaceID, "codex", nil)
	idle.mu.Lock()
	delete(idle.terminals, "still-open")
	idle.mu.Unlock()
	if !errors.Is(terminalErr, errACPCredentialBusy) || busy.retired.Load() {
		t.Fatalf("credential change ignored an open terminal: %v", terminalErr)
	}
	unblock, err := m.drainProfile(ctx, "tenant", a.SpaceID, "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer unblock()
	if !busy.isClosed() || !idle.isClosed() || idle.beginOperation() {
		t.Fatal("drain returned before cleanup or accepted a stale lease")
	}
	for _, k := range []acpProfileKey{{"other", a.SpaceID, "codex"}, {"tenant", "different", "codex"}, {"tenant", a.SpaceID, "another"}} {
		release, err := m.drainProfile(ctx, k.tenant, k.space, k.profile, nil)
		if err != nil {
			t.Fatalf("blocked unrelated profile: %v", err)
		}
		release()
	}
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			if _, err := m.ensure(ctx, "tenant", a.ID, s.ID); !errors.Is(err, errACPCredentialBusy) {
				t.Errorf("new process crossed a credential write: %v", err)
			}
		})
	}
	wg.Wait()
	unblock()
	unblock()
	if rt := ensureSupervisorRuntime(t, m, a, s); rt == idle {
		t.Fatal("released drain returned an invalid generation")
	}
}

func TestACPSupervisorSettingsDrainBeforeCredentialCAS(t *testing.T) {
	m, a, s := acpAuthHarness(t, &fakeACPAdapter{})
	m.h.acp = m
	ctx := context.Background()
	save := func(key, label, policy string) error {
		profiles := map[string]any{}
		for _, id := range []string{"codex", "other"} {
			profiles[id] = map[string]any{"enabled": true, "command": "fake-adapter", "displayName": label, "managed": map[string]any{"api_key": key}}
		}
		return m.h.saveSpaceACP(ctx, "tenant", a.SpaceID, map[string]any{"agents": profiles, "permissionPolicy": policy})
	}
	if err := save("first", "one", "allow"); err != nil {
		t.Fatal(err)
	}
	other, err := m.h.store.CreateSession(ctx, "tenant", "", a.ID, Session{Kind: "acp", Origin: rawJSON(map[string]any{"acpProfileId": "other"})})
	if err != nil {
		t.Fatal(err)
	}
	idle := ensureSupervisorRuntime(t, m, a, s)
	busy := ensureSupervisorRuntime(t, m, a, other)
	if !busy.beginOperation() {
		t.Fatal("could not start operation")
	}
	if err := save("first", "two", "ask"); err != nil {
		t.Fatalf("metadata or approval policy required a credential drain: %v", err)
	}
	if err := save("rotated", "two", "ask"); !errors.Is(err, errACPCredentialBusy) {
		t.Fatalf("rotated credentials during an active operation: %v", err)
	}
	busy.endOperation()
	_, cfg, err := m.h.acpSpace(ctx, "tenant", a.ID, "")
	if err != nil || parseACPConfig(acpMap(cfg)).Agents["codex"].Managed["api_key"] != "first" || idle.retired.Load() || busy.retired.Load() {
		t.Fatal("busy save changed credentials or partly retired the profile set")
	}
	if err := save("rotated", "two", "ask"); err != nil {
		t.Fatal(err)
	}
	if !idle.isClosed() || !busy.isClosed() || ensureSupervisorRuntime(t, m, a, s) == idle {
		t.Fatal("credential CAS did not drain both profiles and release startup admission")
	}
}

func TestACPSupervisorReplacementLoginRetiresOldGeneration(t *testing.T) {
	m, a, s := acpAuthHarness(t, &fakeACPAdapter{})
	ctx := context.Background()
	other, err := m.h.store.CreateSession(ctx, "tenant", "", a.ID, Session{Kind: "acp", Origin: s.Origin})
	if err != nil {
		t.Fatal(err)
	}
	old := ensureSupervisorRuntime(t, m, a, s)
	keep := ensureSupervisorRuntime(t, m, a, other)
	if !old.beginOperation() {
		t.Fatal("could not lease old process")
	}
	// An already-completed out-of-band sign-in invalidates old processes, but
	// a turn still using one must be allowed to deliver its last response.
	if n := m.retireProfileProcesses("tenant", a.SpaceID, "codex", nil, keep); n != 1 {
		t.Fatalf("retired %d processes", n)
	}
	if old.retiring.Load() || old.isClosed() || !old.retired.Load() || keep.retired.Load() {
		t.Fatal("replacement interrupted a turn or invalidated the fresh login")
	}
	if _, err := m.ensure(ctx, "tenant", a.ID, s.ID); !errors.Is(err, errACPRuntimeBusy) {
		t.Fatalf("retired process accepted new work: %v", err)
	}
	existing := context.WithValue(ctx, acpExistingOnlyKey{}, true)
	if got, err := m.ensure(existing, "tenant", a.ID, s.ID); err != nil || got != old {
		t.Fatalf("pending decision lost its original process: %v", err)
	}
	old.endOperation()
	awaitACPShutdown(t, old)
	if rt := ensureSupervisorRuntime(t, m, a, other); rt != keep {
		t.Fatal("fresh login process replaced")
	}
	if rt := ensureSupervisorRuntime(t, m, a, s); rt == old {
		t.Fatal("retired generation re-admitted")
	}
}

func TestACPSupervisorRetirementJoinsLastUnlock(t *testing.T) {
	m, a, s := acpAuthHarness(t, &fakeACPAdapter{})
	rt := ensureSupervisorRuntime(t, m, a, s)
	// Simulate an idle check or reconnect relinquishing its lock after the
	// final callback. No more releases will wake the supervisor.
	rt.authMu.Lock()
	rt.retired.Store(true)
	err := rt.closeRetired()
	rt.authMu.Unlock()
	if !errors.Is(err, errACPRuntimeBusy) {
		t.Fatalf("retirement did not defer to existing lock: %v", err)
	}
	awaitACPShutdown(t, rt)
}

func TestACPSupervisorSharedStartOutlivesCallerAndRestartsAfterExit(t *testing.T) {
	started, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	var starts atomic.Int32
	fake := &fakeACPAdapter{onRPC: func(_ string, rpc map[string]any, _ func(any)) bool {
		if rpc["method"] == "initialize" && starts.Add(1) == 1 {
			close(started)
			<-resume
		}
		return false
	}}
	m, a, s := acpAuthHarness(t, fake)
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	first, abandon := context.WithCancel(ctx)
	defer abandon()
	caller := make(chan error, 1)
	go func() {
		_, err := m.ensure(first, "tenant", a.ID, s.ID)
		caller <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("initialize never started")
	}
	abandon()
	if err := <-caller; !errors.Is(err, context.Canceled) {
		t.Fatalf("caller did not leave shared startup: %v", err)
	}
	const n = 12
	var wg sync.WaitGroup
	var results [n]*acpLiveRuntime
	for i := range n {
		wg.Go(func() {
			var err error
			results[i], err = m.ensure(ctx, "tenant", a.ID, s.ID)
			if err != nil {
				t.Errorf("waiter %d: %v", i, err)
			}
		})
	}
	release()
	wg.Wait()
	for _, rt := range results {
		if rt == nil || rt != results[0] || starts.Load() != 1 {
			t.Fatalf("waiters did not share a live generation: starts=%d", starts.Load())
		}
	}
	old := results[0]
	fake.exit(old.processID)
	awaitACPShutdown(t, old)
	if next := ensureSupervisorRuntime(t, m, a, s); next == old || starts.Load() != 2 || fake.loadCount() != 1 {
		t.Fatalf("process exit failed to recover: starts=%d loads=%d", starts.Load(), fake.loadCount())
	}
}

func TestACPSupervisorRetireDuringSharedStart(t *testing.T) {
	started, proceed := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(proceed) })
	var launches atomic.Int32
	fake := &fakeACPAdapter{onRPC: func(_ string, rpc map[string]any, send func(any)) bool {
		if rpc["method"] == "initialize" && launches.Add(1) == 1 {
			close(started)
			<-proceed
		}
		return false
	}}
	m, a, s := acpAuthHarness(t, fake)
	defer release()
	// A start that does not finish within the drain's wait is reported busy.
	wait := acpDrainStopWait
	acpDrainStopWait = 200 * time.Millisecond
	t.Cleanup(func() { acpDrainStopWait = wait })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := m.ensure(ctx, "tenant", a.ID, s.ID)
		result <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("missing initialize")
	}
	if _, err := m.drainProfile(ctx, "tenant", a.SpaceID, "codex", nil); !errors.Is(err, errACPCredentialBusy) {
		t.Fatalf("drain missed active start: %v", err)
	}
	if n := m.retireProfileProcesses("tenant", a.SpaceID, "codex", nil); n != 1 {
		t.Fatalf("missed start: %d", n)
	}
	release()
	if err := <-result; !errors.Is(err, errACPCredentialBusy) {
		t.Fatalf("published obsolete generation: %v", err)
	}
	m.mu.Lock()
	rt := m.runtimes["tenant\x00"+s.ID]
	m.mu.Unlock()
	if rt == nil || !rt.retired.Load() || launches.Load() != 1 {
		t.Fatal("lost cleanup ownership of the retired start")
	}
	awaitACPShutdown(t, rt)
}

func TestACPSupervisorDeviceReplacementFencesOldPoll(t *testing.T) {
	rig := newDeviceTestRig(t)
	h := rig.h
	ctx := context.Background()
	busy := &acpLiveRuntime{tenantID: "tenant", spaceID: rig.space.ID, profileID: "codex", done: make(chan struct{}), currentRunID: "running"}
	h.acp = &acpRuntimeManager{h: h, runtimes: map[string]*acpLiveRuntime{"busy": busy}}
	if _, err := h.startACPDeviceAttempt(ctx, "user", "tenant", rig.space.ID, "codex"); !errors.Is(err, errACPCredentialBusy) || busy.retired.Load() {
		t.Fatalf("login interrupted an active writer: %v", err)
	}
	delete(h.acp.runtimes, "busy")
	old := rig.start(t) // busy refusal must have released its exact claim
	if err := h.cancelACPDeviceAttempt(ctx, "other", "tenant", rig.space.ID, "codex", old.AttemptID); err == nil {
		t.Fatal("a different principal could replace the login")
	}
	if err := h.cancelACPDeviceAttempt(ctx, "user", "tenant", rig.space.ID, "codex", old.AttemptID); err != nil {
		t.Fatal(err)
	}
	next := rig.start(t)
	rig.advance(6 * time.Second)
	if _, err := h.pollACPDeviceAttempt(ctx, "user", "tenant", rig.space.ID, "codex", old.AttemptID); err != nil {
		t.Fatal(err)
	}
	if token, _ := authLockOwner(t, h.deps, rig.space.ID, "codex"); token != next.AttemptID || rig.exchanges.Load() != 0 || rig.writes.Load() != 0 {
		t.Fatal("stale poll touched the replacement's lock or credentials")
	}
	// A chat start can finish this exact pending login without the browser.
	// Its not-yet-launched process must not retire itself on login success.
	flight := &acpRuntimeStart{tenantID: "tenant", spaceID: rig.space.ID, profileID: "codex"}
	flight.claiming.Store(true)
	h.acp.starting = map[string]*acpRuntimeStart{"chat": flight}
	_, exec, err := h.acpSpaceRunner(ctx, "tenant", rig.space.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.acquireACPTransientAuthLock(ctx, "tenant", rig.space.ID, "codex", "protocol", "chat", time.Minute, exec); err != nil || rig.writes.Load() != 1 || flight.retired {
		t.Fatalf("replacement credential writes=%d retired=%v err=%v", rig.writes.Load(), flight.retired, err)
	}
}

func TestACPSupervisorDrainRejectsUnconfirmedCleanup(t *testing.T) {
	fake := &fakeACPAdapter{failClose: true}
	m, a, s := acpAuthHarness(t, fake)
	rt := ensureSupervisorRuntime(t, m, a, s)
	for range 2 {
		if _, err := m.drainProfile(context.Background(), "tenant", a.SpaceID, "codex", nil); !errors.Is(err, errACPCleanupUnconfirmed) {
			t.Fatalf("credential write allowed after unconfirmed cleanup: %v", err)
		}
	}
	if quiet, err := rt.closeQuiesced(nil); quiet || !errors.Is(err, errACPCleanupUnconfirmed) {
		t.Fatalf("caller lost cleanup result: quiet=%v err=%v", quiet, err)
	}
}
