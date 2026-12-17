// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestWorkspaceParallelSharedLeasesAndExclusiveFencing(t *testing.T) {
	h, a := workspaceGuardTestHandler(t)
	ctx := context.Background()
	if err := h.deps.Gorm.Table("spaces").Where("id=?", a.SpaceID).Update("workspace_status", "running").Error; err != nil {
		t.Fatal(err)
	}

	// 1. Multiple shared operations run in parallel without mutating workspace_status.
	const workers = 5
	leases := make([]*workspaceLease, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			leases[idx], errs[idx] = h.acquireSpaceInfrastructure(ctx, "tenant", a.SpaceID)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil || leases[i] == nil {
			t.Fatalf("parallel shared lease %d failed: %v", i, err)
		}
		if !leases[i].Shared {
			t.Fatalf("lease %d was not marked shared", i)
		}
	}

	space, err := h.store.GetSpace(ctx, "tenant", a.SpaceID)
	if err != nil {
		t.Fatal(err)
	}
	if space.WorkspaceStatus != "running" {
		t.Fatalf("shared leases mutated workspace_status to %q", space.WorkspaceStatus)
	}

	// 2. Chat runs succeed in parallel while shared leases are held.
	sess, err := h.store.CreateSession(ctx, "tenant", "", a.ID, Session{})
	if err != nil {
		t.Fatal(err)
	}
	run, err := h.store.StartRun(ctx, "tenant", a.ID, sess.ID, "parallel chat", nil, nil)
	if err != nil {
		t.Fatalf("chat run blocked by parallel shared leases: %v", err)
	}
	if err := h.store.guardRunWorkspace(ctx, "tenant", a.ID, sess.ID, run.ID); err != nil {
		t.Fatalf("run workspace guard blocked by parallel shared leases: %v", err)
	}

	// 3. Exclusive lifecycle operations are blocked while any shared lease is active.
	for _, op := range []string{"stopping", "migrating", "deleting", "configuring"} {
		if ex, err := h.acquireSpaceWorkspace(ctx, "tenant", a.SpaceID, op, false, nil); err == nil {
			ex.release()
			t.Fatalf("exclusive %s bypassed %d active shared leases", op, workers)
		} else if !errors.Is(err, errWorkspaceStarting) {
			t.Fatalf("exclusive %s returned unexpected error: %v", op, err)
		}
	}

	// Releasing all but one still blocks exclusive operations.
	for i := 0; i < workers-1; i++ {
		leases[i].release()
	}
	if ex, err := h.acquireSpaceWorkspace(ctx, "tenant", a.SpaceID, "migrating", false, nil); err == nil {
		ex.release()
		t.Fatal("exclusive migrating bypassed remaining shared lease")
	}

	// Releasing the final shared lease allows exclusive operations.
	leases[workers-1].release()
	ex, err := h.acquireSpaceWorkspace(ctx, "tenant", a.SpaceID, "migrating", false, nil)
	if err != nil {
		t.Fatalf("exclusive migrating failed after all shared leases released: %v", err)
	}
	// 4. While an exclusive lease is held, shared leases and chat runs are blocked.
	if sh, err := h.acquireSpaceInfrastructure(ctx, "tenant", a.SpaceID); err == nil {
		sh.release()
		t.Fatal("shared lease bypassed active exclusive migrating lease")
	} else if !errors.Is(err, errWorkspaceStarting) {
		t.Fatalf("unexpected shared rejection during migration: %v", err)
	}
	sess2, _ := h.store.CreateSession(ctx, "tenant", "", a.ID, Session{})
	if _, err := h.store.StartRun(ctx, "tenant", a.ID, sess2.ID, "blocked chat", nil, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("chat run bypassed exclusive migrating lease: %v", err)
	}
	ex.release()

	// 5. After exclusive release, shared operations resume immediately.
	sh, err := h.acquireSpaceInfrastructure(ctx, "tenant", a.SpaceID)
	if err != nil {
		t.Fatalf("shared lease failed after exclusive release: %v", err)
	}
	sh.release()
}

func TestWorkspaceParallelACPProfilesIsolateUncertainty(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	h := codemodeToolHarness(t, d, "rnr_parallel_profiles", func(method string, _ map[string]any, _ func(string, string, any)) (any, func()) {
		switch method {
		case "sys.info":
			return map[string]any{"kind": "computer", "storageRoot": "/srv/zakura", "capabilities": map[string]any{"host": true, "docker": true}}, nil
		case "docker.list":
			return []acpSidecarContainer{}, nil
		default:
			return map[string]any{}, nil
		}
	})
	ctx := context.Background()
	node := "node"
	space, err := h.store.CreateSpace(ctx, "tenant", Space{Name: "Parallel", RuntimeNodeID: &node, WorkspaceKind: "host", WorkspaceStatus: "running"})
	if err != nil {
		t.Fatal(err)
	}
	a := Agent{SpaceID: space.ID}
	_, target, err := h.acpSpaceRunner(ctx, "tenant", a.SpaceID)
	if err != nil {
		t.Fatal(err)
	}

	// Two different ACP profiles claim shared infrastructure + per-profile auth locks concurrently.
	codexLease, err := h.acquireSpaceInfrastructure(ctx, "tenant", a.SpaceID)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.acquireACPAuthLock(ctx, "tenant", a.SpaceID, "codex", "protocol", "codex-tok", time.Minute, target); err != nil {
		t.Fatal(err)
	}
	if err := codexLease.bindSharedProfile(ctx, "codex"); err != nil {
		t.Fatal(err)
	}

	opencodeLease, err := h.acquireSpaceInfrastructure(ctx, "tenant", a.SpaceID)
	if err != nil {
		t.Fatalf("opencode shared lease blocked by codex: %v", err)
	}
	if err := h.acquireACPAuthLock(ctx, "tenant", a.SpaceID, "opencode", "protocol", "opencode-tok", time.Minute, target); err != nil {
		t.Fatalf("opencode auth lock blocked by codex: %v", err)
	}
	if err := opencodeLease.bindSharedProfile(ctx, "opencode"); err != nil {
		t.Fatal(err)
	}

	// Same-profile concurrent writer is still serialized by acp_profile_auth_locks.
	if err := h.acquireACPAuthLock(ctx, "tenant", a.SpaceID, "codex", "protocol", "codex-tok-2", time.Minute, target); !errors.Is(err, errACPAuthBusy) {
		t.Fatalf("concurrent same-profile codex lock was not blocked: %v", err)
	}

	// Quarantine codex with an uncertain error: opencode and chat runs continue unaffected,
	// while exclusive migration remains fenced until codex is recovered.
	_ = codexLease.uncertain(errors.New("codex network dropped"))
	codexLease.release()

	opencodeLease.release()
	if err := h.releaseACPAuthLock(ctx, "tenant", a.SpaceID, "opencode", "opencode-tok"); err != nil {
		t.Fatal(err)
	}

	// New opencode operation succeeds while codex is quarantined.
	opencodeLease2, err := h.acquireSpaceInfrastructure(ctx, "tenant", a.SpaceID)
	if err != nil {
		t.Fatalf("opencode blocked by quarantined codex: %v", err)
	}
	opencodeLease2.release()

	// Exclusive migration is still blocked with codex diagnostic.
	if ex, err := h.acquireSpaceWorkspace(ctx, "tenant", a.SpaceID, "migrating", false, nil); err == nil {
		ex.release()
		t.Fatal("exclusive migration bypassed quarantined codex shared lease")
	} else if !strings.Contains(err.Error(), "codex") || !strings.Contains(err.Error(), "codex network dropped") {
		t.Fatalf("missing codex diagnostic on exclusive block: %v", err)
	}

	// Generic workspace acknowledgement must NOT bypass profile recovery for a profile-bound shared lease.
	if err := h.acknowledgeAbsentSpaceWorkspace(ctx, "tenant", a.SpaceID, codexLease.Token); err == nil {
		t.Fatal("acknowledgeAbsentSpaceWorkspace bypassed profile recovery")
	}
	// Reconciling codex's expired profile recovery clears both codex's auth lock and shared lease.
	if _, err := h.deps.DB.Exec(`UPDATE acp_profile_auth_locks SET expires_at=0 WHERE tenant_id='tenant' AND space_id=? AND profile_id='codex'`, a.SpaceID); err != nil {
		t.Fatal(err)
	}
	state, err := h.loadACPAuthRecovery(ctx, "tenant", a.SpaceID, "codex")
	if err != nil || !state.WorkspaceShared || state.WorkspaceToken != codexLease.Token {
		t.Fatalf("unexpected codex recovery state: %+v %v", state, err)
	}
	if err := h.reconcileACPAuthentication(ctx, "tenant", a.SpaceID, "codex", state.recoveryToken()); err != nil {
		t.Fatalf("reconcileACPAuthentication failed for shared lease: %v", err)
	}
	ex, err := h.acquireSpaceWorkspace(ctx, "tenant", a.SpaceID, "migrating", false, nil)
	if err != nil {
		t.Fatalf("exclusive migration failed after codex shared lease cleared: %v", err)
	}
	ex.release()
}
