// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

func TestACPStartFailureReleasesOnlyConfirmedCleanup(t *testing.T) {
	for _, phase := range []string{"initialize", "session/new"} {
		for _, failClose := range []bool{false, true} {
			name := phase + "/cleaned"
			if failClose {
				name = phase + "/unknown"
			}
			t.Run(name, func(t *testing.T) {
				fake := &fakeACPAdapter{failClose: failClose}
				fake.onRPC = func(process string, rpc map[string]any, send func(any)) bool {
					if process == "pty-1" && rpc["method"] == phase {
						send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "error": map[string]any{"code": -32603, "message": "fixture startup failed"}})
						return true
					}
					return false
				}
				manager, agent, session := acpAuthHarness(t, fake)
				manager.h.acp = manager
				ctx := context.Background()
				if _, err := manager.ensure(ctx, "tenant", agent.ID, session.ID); err == nil {
					t.Fatal("startup unexpectedly succeeded")
				}
				assertACPInfrastructureClaims(t, manager.h, agent.SpaceID, failClose)
				state, err := manager.snapshot(ctx, "tenant", agent.ID, session.ID)
				if err != nil || state["state"] != "error" || state["processClosed"] != !failClose {
					t.Fatalf("startup lifecycle lost: %+v %v", state, err)
				}
				manager.mu.Lock()
				retained := manager.runtimes["tenant\x00"+session.ID]
				manager.mu.Unlock()
				if retained == nil {
					t.Fatal("startup discarded the original process handle")
				}
				if failClose {
					if _, err = manager.ensure(ctx, "tenant", agent.ID, session.ID); !errors.Is(err, errACPCleanupUnconfirmed) {
						t.Fatalf("uncertain process was retried: %v", err)
					}
					return
				}
				actor := acpMCPUser(t, manager.h)
				if state, err := manager.h.closeACP(ctx, actor, agent.ID, session.ID); err != nil || state["state"] != "closed" || state["error"] != nil {
					t.Fatalf("confirmed cleanup could not close: %+v %v", state, err)
				}
				if rt, err := manager.ensure(ctx, "tenant", agent.ID, session.ID); err != nil || rt.snapshot()["state"] != "idle" {
					t.Fatalf("cleaned startup could not retry: %v", err)
				}
			})
		}
	}
}

func TestACPImagePullFailurePreservesRetryableStatus(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	pulls := 0
	h := builtinToolHarness(t, d, "rnr_acp-pull-failure", func(method string, params map[string]any) (any, error) {
		switch method {
		case "sys.info":
			return map[string]any{"storageRoot": "/srv/zakura", "capabilities": map[string]any{"host": true}}, nil
		case "docker.images":
			return []any{}, nil
		case "docker.pull":
			pulls++
			return nil, errors.New("Docker daemon unavailable")
		default:
			t.Errorf("pull failure reached a remote effect: %s", method)
			return nil, errors.New("unexpected RPC")
		}
	})
	node := "node"
	space, err := h.store.CreateSpace(context.Background(), "tenant", Space{Name: "S", RuntimeNodeID: &node, WorkspaceKind: "host"})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := h.store.CreateAgent(context.Background(), "tenant", Agent{Name: "A", SpaceID: space.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err = h.saveSpaceACP(context.Background(), "tenant", space.ID, map[string]any{"agents": map[string]any{"codex": map[string]any{"enabled": true, "setupMode": "oauth", "modelProvider": "native"}}}); err != nil {
		t.Fatal(err)
	}
	session, err := h.store.CreateSession(context.Background(), "tenant", "", agent.ID, Session{Kind: "acp", Origin: json.RawMessage(`{"acpProfileId":"codex"}`)})
	if err != nil {
		t.Fatal(err)
	}
	h.acp = newACPRuntimeManager(h)
	ctx := context.Background()
	router := chi.NewRouter()
	router.Get("/agents/{id}/sessions/{sid}/acp-runtime", h.getACPRuntime)
	actor := acpMCPUser(t, h)
	for i := 0; i < 2; i++ {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/agents/"+agent.ID+"/sessions/"+session.ID+"/acp-runtime", nil)
		router.ServeHTTP(w, r.WithContext(httpx.WithPrincipal(r.Context(), actor)))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Docker daemon unavailable") {
			t.Fatalf("GET lost original startup failure: %d %s", w.Code, w.Body.String())
		}
	}
	assertACPInfrastructureClaims(t, h, space.ID, false)
	if pulls != 1 {
		t.Fatalf("GET retried failed startup %d times", pulls)
	}
	// No live process was created, so closing is idempotent even after a restart.
	h.acp = newACPRuntimeManager(h)
	if state, err := h.closeACP(ctx, actor, agent.ID, session.ID); err != nil || state["state"] != "closed" {
		t.Fatalf("failed preflight could not close: %+v %v", state, err)
	}
	if _, err = h.reconnectACP(ctx, actor, agent.ID, session.ID); err == nil || !strings.Contains(err.Error(), "Docker daemon unavailable") {
		t.Fatalf("explicit retry was blocked by stale infrastructure: %v", err)
	}
	if pulls != 2 {
		t.Fatalf("explicit retry did not pull again: %d", pulls)
	}
	assertACPInfrastructureClaims(t, h, space.ID, false)
}

func TestACPAttachFailureReleasesClaimsAfterContainerRemoval(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	home := newACPHomeFixture()
	removed := false
	h := builtinToolHarness(t, d, "rnr_acp-attach-failure", func(method string, params map[string]any) (any, error) {
		switch method {
		case "sys.info":
			return map[string]any{"storageRoot": "/srv/zakura", "capabilities": map[string]any{"host": true, "privateHomeV1": true, "privateCreateV1": true, "privateAtomicFS": true, "filesystemNoFollowStat": true}}, nil
		case "host.fs.reserveHome", "host.fs.checkHome", "host.fs.list", "host.fs.stat", "host.fs.read", "host.fs.write":
			return home.run(method, params)
		case "host.fs.mkdir":
			return map[string]any{"abs": "/srv/zakura/workspace"}, nil
		case "docker.images":
			return []any{}, nil
		case "docker.pull":
			return nil, nil
		case "docker.create":
			return map[string]any{"dockerId": "original-adapter"}, nil
		case "docker.attach":
			return nil, errors.New("attach response lost")
		case "docker.stop":
			if params["id"] != "original-adapter" || params["remove"] != true {
				t.Errorf("cleanup targeted the wrong container: %+v", params)
			}
			removed = true
			return nil, nil
		default:
			t.Errorf("unexpected method: %s", method)
			return nil, errors.New("unexpected RPC")
		}
	})
	node := "node"
	space, err := h.store.CreateSpace(context.Background(), "tenant", Space{Name: "S", RuntimeNodeID: &node, WorkspaceKind: "host"})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := h.store.CreateAgent(context.Background(), "tenant", Agent{Name: "A", SpaceID: space.ID})
	if err != nil {
		t.Fatal(err)
	}
	session, err := h.store.CreateSession(context.Background(), "tenant", "", agent.ID, Session{Kind: "acp"})
	if err != nil {
		t.Fatal(err)
	}
	manager := &acpRuntimeManager{h: h}
	_, err = manager.start(context.Background(), "tenant", agent.ID, session.ID, "codex", "", session, map[string]any{"command": "adapter", "image": "fixture-adapter", "setup": acpSetup{ID: "codex", SetupMode: "oauth"}})
	var stopped acpStartStoppedError
	if !errors.As(err, &stopped) || !removed {
		t.Fatalf("confirmed container cleanup was lost: removed=%v err=%v", removed, err)
	}
	assertACPInfrastructureClaims(t, h, space.ID, false)
}

func TestACPStatusDuringStartupDoesNotWaitForProcess(t *testing.T) {
	manager, agent, session := acpAuthHarness(t, &fakeACPAdapter{})
	manager.mu.Lock()
	manager.starting["tenant\x00"+session.ID] = &acpRuntimeStart{done: make(chan struct{})}
	manager.mu.Unlock()
	state, err := manager.snapshot(context.Background(), "tenant", agent.ID, session.ID)
	if err != nil || state["state"] != "starting" || state["profileId"] != "codex" {
		t.Fatalf("starting status missing: %+v %v", state, err)
	}
}

func TestACPImageSkipsPullWhenCachedAndSurvivesCallerTimeout(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	image := acpAdapterImage("codex", "")
	cached := true
	pullStarted := make(chan struct{}, 1)
	finishPull := make(chan error, 1)
	pulls := 0
	home := newACPHomeFixture()
	h := builtinToolHarness(t, d, "rnr_acp-pull-cache", func(method string, params map[string]any) (any, error) {
		switch method {
		case "sys.info":
			return map[string]any{"storageRoot": "/srv/zakura", "capabilities": map[string]any{"host": true, "privateHomeV1": true, "privateCreateV1": true, "privateAtomicFS": true, "filesystemNoFollowStat": true}}, nil
		case "docker.images":
			if cached {
				return []map[string]any{{"image": image, "id": "sha256:local-ready"}}, nil
			}
			return []any{}, nil
		case "docker.pull":
			pulls++
			pullStarted <- struct{}{}
			return nil, <-finishPull
		case "host.fs.mkdir":
			if params["path"] == "/" {
				return map[string]any{"abs": "/srv/zakura/workspace"}, nil
			}
			fallthrough
		case "host.fs.reserveHome", "host.fs.checkHome", "host.fs.list", "host.fs.stat", "host.fs.read", "host.fs.write":
			return home.run(method, params)
		case "docker.create":
			return map[string]any{"dockerId": "cached-adapter"}, nil
		case "docker.attach":
			return nil, errors.New("stop at attach after image check")
		case "docker.stop":
			return map[string]any{"ok": true}, nil
		default:
			return nil, errors.New("unexpected RPC: " + method)
		}
	})
	node := "node"
	space, err := h.store.CreateSpace(context.Background(), "tenant", Space{Name: "S", RuntimeNodeID: &node, WorkspaceKind: "host"})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := h.store.CreateAgent(context.Background(), "tenant", Agent{Name: "A", SpaceID: space.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err = h.saveSpaceACP(context.Background(), "tenant", space.ID, map[string]any{"agents": map[string]any{"codex": map[string]any{"enabled": true, "setupMode": "oauth", "modelProvider": "native"}}}); err != nil {
		t.Fatal(err)
	}
	h.acp = newACPRuntimeManager(h)

	// 1. Cached local image skips docker.pull completely.
	s1, err := h.store.CreateSession(context.Background(), "tenant", "", agent.ID, Session{Kind: "acp", Origin: json.RawMessage(`{"acpProfileId":"codex"}`)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.acp.ensure(context.Background(), "tenant", agent.ID, s1.ID)
	if err == nil || !strings.Contains(err.Error(), "stop at attach after image check") || pulls != 0 {
		t.Fatalf("expected cached image to skip docker.pull, pulls=%d err=%v", pulls, err)
	}

	// 2. Uncached image continues pulling in background even if caller ctx times out early.
	cached = false
	s2, err := h.store.CreateSession(context.Background(), "tenant", "", agent.ID, Session{Kind: "acp", Origin: json.RawMessage(`{"acpProfileId":"codex"}`)})
	if err != nil {
		t.Fatal(err)
	}
	shortCtx, cancelShort := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancelShort()
	_, err = h.acp.ensure(shortCtx, "tenant", agent.ID, s2.ID)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected short caller context to time out cleanly, got %v", err)
	}
	<-pullStarted
	state, snapErr := h.acp.snapshot(context.Background(), "tenant", agent.ID, s2.ID)
	if snapErr != nil || state["state"] != "starting" {
		t.Fatalf("expected background pull to remain in starting state, got %+v %v", state, snapErr)
	}
	finishPull <- errors.New("pull finished")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		state, _ = h.acp.snapshot(context.Background(), "tenant", agent.ID, s2.ID)
		if state != nil && state["state"] == "error" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if state == nil || state["state"] != "error" || state["code"] != acpCodeImageNotReady || !strings.Contains(acpText(state["errorDetail"]), "pull finished") {
		t.Fatalf("background pull did not complete after caller timeout: %+v", state)
	}
}

func TestACPReadOnlyPreflightFailureReleasesWorkspaceLease(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	image := acpAdapterImage("codex", "")
	h := builtinToolHarness(t, d, "rnr_acp-preflight-release", func(method string, params map[string]any) (any, error) {
		switch method {
		case "sys.info":
			// Missing required capabilities triggers a read-only preflight failure before any write.
			return map[string]any{"storageRoot": "/srv/zakura", "capabilities": map[string]any{"host": true}}, nil
		case "docker.images":
			return []map[string]any{{"image": image, "id": "sha256:local-ready"}}, nil
		default:
			return nil, errors.New("unexpected RPC: " + method)
		}
	})
	node := "node"
	space, err := h.store.CreateSpace(context.Background(), "tenant", Space{Name: "S", RuntimeNodeID: &node, WorkspaceKind: "host"})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := h.store.CreateAgent(context.Background(), "tenant", Agent{Name: "A", SpaceID: space.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err = h.saveSpaceACP(context.Background(), "tenant", space.ID, map[string]any{"agents": map[string]any{"codex": map[string]any{"enabled": true, "setupMode": "oauth", "modelProvider": "native"}}}); err != nil {
		t.Fatal(err)
	}
	h.acp = newACPRuntimeManager(h)
	s1, err := h.store.CreateSession(context.Background(), "tenant", "", agent.ID, Session{Kind: "acp", Origin: json.RawMessage(`{"acpProfileId":"codex"}`)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.acp.ensure(context.Background(), "tenant", agent.ID, s1.ID)
	if err == nil || !strings.Contains(err.Error(), "runtime node requires an update") {
		t.Fatalf("expected capability preflight error, got: %v", err)
	}
	var leases, sharedLeases, locks int
	_ = d.DB.QueryRow(`SELECT COUNT(*) FROM computer_workspace_leases WHERE space_id=?`, space.ID).Scan(&leases)
	_ = d.DB.QueryRow(`SELECT COUNT(*) FROM computer_workspace_shared_leases WHERE space_id=?`, space.ID).Scan(&sharedLeases)
	_ = d.DB.QueryRow(`SELECT COUNT(*) FROM acp_profile_auth_locks WHERE space_id=?`, space.ID).Scan(&locks)
	if leases != 0 || sharedLeases != 0 || locks != 0 {
		t.Fatalf("read-only preflight failure leaked claims: leases=%d sharedLeases=%d locks=%d", leases, sharedLeases, locks)
	}
}

func TestACPStartWaitsForTransientLeaseAndFailsFastOnUncertainLease(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	image := acpAdapterImage("codex", "")
	home := newACPHomeFixture()
	h := builtinToolHarness(t, d, "rnr_acp-transient-lease", func(method string, params map[string]any) (any, error) {
		switch method {
		case "sys.info":
			return map[string]any{"storageRoot": "/srv/zakura", "capabilities": map[string]any{"host": true, "privateHomeV1": true, "privateCreateV1": true, "privateAtomicFS": true, "filesystemNoFollowStat": true}}, nil
		case "docker.images":
			return []map[string]any{{"image": image, "id": "sha256:local-ready"}}, nil
		case "host.fs.mkdir":
			if params["path"] == "/" {
				return map[string]any{"abs": "/srv/zakura/workspace"}, nil
			}
			fallthrough
		case "host.fs.reserveHome", "host.fs.checkHome", "host.fs.list", "host.fs.stat", "host.fs.read", "host.fs.write":
			return home.run(method, params)
		case "docker.create":
			return map[string]any{"dockerId": "adapter-ok"}, nil
		case "docker.attach":
			return nil, errors.New("reached attach after lease wait")
		case "docker.stop":
			return map[string]any{"ok": true}, nil
		default:
			return nil, errors.New("unexpected RPC: " + method)
		}
	})
	node := "node"
	space, err := h.store.CreateSpace(context.Background(), "tenant", Space{Name: "S", RuntimeNodeID: &node, WorkspaceKind: "host"})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := h.store.CreateAgent(context.Background(), "tenant", Agent{Name: "A", SpaceID: space.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err = h.saveSpaceACP(context.Background(), "tenant", space.ID, map[string]any{"agents": map[string]any{"codex": map[string]any{"enabled": true, "setupMode": "oauth", "modelProvider": "native"}}}); err != nil {
		t.Fatal(err)
	}
	h.acp = newACPRuntimeManager(h)

	// 1. Transient active exclusive lease held briefly should allow the waiting ACP start to proceed.
	lease, err := h.acquireSpaceWorkspace(context.Background(), "tenant", space.ID, "starting", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(180 * time.Millisecond)
		lease.release()
	}()
	s1, _ := h.store.CreateSession(context.Background(), "tenant", "", agent.ID, Session{Kind: "acp", Origin: json.RawMessage(`{"acpProfileId":"codex"}`)})
	_, err = h.acp.ensure(context.Background(), "tenant", agent.ID, s1.ID)
	if err == nil || !strings.Contains(err.Error(), "reached attach after lease wait") {
		t.Fatalf("expected ACP start to wait for transient lease release, got: %v", err)
	}

	// 2. An uncertain shared lease on an unrelated profile must NOT block codex (parallel profiles).
	unrelatedLease, err := h.acquireSpaceInfrastructure(context.Background(), "tenant", space.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := unrelatedLease.bindSharedProfile(context.Background(), "opencode"); err != nil {
		t.Fatal(err)
	}
	_ = unrelatedLease.uncertain(errors.New("unrelated profile crash"))
	sParallel, _ := h.store.CreateSession(context.Background(), "tenant", "", agent.ID, Session{Kind: "acp", Origin: json.RawMessage(`{"acpProfileId":"codex"}`)})
	_, err = h.acp.ensure(context.Background(), "tenant", agent.ID, sParallel.ID)
	if err == nil || !strings.Contains(err.Error(), "reached attach after lease wait") {
		t.Fatalf("expected codex to start in parallel despite unrelated opencode uncertain lease, got: %v", err)
	}
	if _, err := d.DB.Exec(`DELETE FROM computer_workspace_shared_leases WHERE token=?`, unrelatedLease.Token); err != nil {
		t.Fatal(err)
	}

	// 3. Retained uncertain exclusive workspace lease must fail fast with recovery diagnostics.
	uncertainLease, err := h.acquireSpaceWorkspace(context.Background(), "tenant", space.ID, "starting", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = uncertainLease.uncertain(errors.New("previous crash"))
	start := time.Now()
	s2, _ := h.store.CreateSession(context.Background(), "tenant", "", agent.ID, Session{Kind: "acp", Origin: json.RawMessage(`{"acpProfileId":"codex"}`)})
	_, err = h.acp.ensure(context.Background(), "tenant", agent.ID, s2.ID)
	if !errors.Is(err, errWorkspaceStarting) || !strings.Contains(err.Error(), "previous crash") {
		t.Fatalf("expected uncertain lease diagnostic wrapping errWorkspaceStarting, got: %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("uncertain lease should fail fast, took %v", time.Since(start))
	}
}

func TestACPPreStartFailureMarksProcessClosedSoCloseSucceeds(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	store := NewStore(d)
	h := &handler{deps: d, store: store, hub: newRunnerHub(d)}
	h.service = NewService(store)
	h.acp = newACPRuntimeManager(h)
	space, err := store.CreateSpace(context.Background(), "tenant", Space{Name: "S", WorkspaceKind: "host"})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := store.CreateAgent(context.Background(), "tenant", Agent{Name: "A", SpaceID: space.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err = h.saveSpaceACP(context.Background(), "tenant", space.ID, map[string]any{"agents": map[string]any{"codex": map[string]any{"enabled": true, "setupMode": "oauth", "modelProvider": "native"}}}); err != nil {
		t.Fatal(err)
	}
	// Space has no runtime node bound, so startup fails in resolveACPHost before any remote process exists.
	s1, err := store.CreateSession(context.Background(), "tenant", "", agent.ID, Session{Kind: "acp", Origin: json.RawMessage(`{"acpProfileId":"codex"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.acp.ensure(context.Background(), "tenant", agent.ID, s1.ID); err == nil {
		t.Fatal("expected pre-start failure without bound runtime node")
	}
	snap, err := h.acp.snapshot(context.Background(), "tenant", agent.ID, s1.ID)
	if err != nil || snap == nil || snap["processClosed"] != true {
		t.Fatalf("expected processClosed=true after pre-start failure, got %+v %v", snap, err)
	}
	actor := httpx.Principal{TenantID: "tenant", UserID: "user-1", Role: "owner"}
	closed, err := h.closeACP(context.Background(), actor, agent.ID, s1.ID)
	if err != nil || closed["state"] != "closed" {
		t.Fatalf("expected closeACP to succeed on pre-start failure, got %+v %v", closed, err)
	}

	// Profile lookup failure (e.g. disabled profile) also records processClosed=true.
	s2, err := store.CreateSession(context.Background(), "tenant", "", agent.ID, Session{Kind: "acp", Origin: json.RawMessage(`{"acpProfileId":"missing"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.acp.ensure(context.Background(), "tenant", agent.ID, s2.ID); err == nil {
		t.Fatal("expected acpProfile failure")
	}
	closed2, err := h.closeACP(context.Background(), actor, agent.ID, s2.ID)
	if err != nil || closed2["state"] != "closed" {
		t.Fatalf("expected closeACP to succeed after acpProfile failure, got %+v %v", closed2, err)
	}
}
