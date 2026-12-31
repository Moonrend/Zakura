// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

func insertACPLease(t *testing.T, h *handler, space string, intent workspaceIntent, updated, expires int64) string {
	t.Helper()
	raw, _ := json.Marshal(intent)
	token := h.store.id()
	if _, err := h.deps.DB.Exec(`INSERT INTO computer_workspace_shared_leases(token,space_id,tenant_id,operation,expires_at,intent_json,updated_at,workspace_generation) VALUES(?,?,?,?,?,?,?,0)`, token, space, "tenant", "configuring", expires, string(raw), updated); err != nil {
		t.Fatal(err)
	}
	return token
}

func insertACPLock(t *testing.T, h *handler, space, profile, kind string, expires int64) {
	t.Helper()
	if _, err := h.deps.DB.Exec(`INSERT INTO acp_profile_auth_locks(tenant_id,space_id,profile_id,token,kind,expires_at,updated_at,node_id,computer_id,workspace_instance_id,workspace_generation) VALUES('tenant',?,?,?,?,?,?,'node','computer','',0)`, space, profile, h.store.id(), kind, expires, expires-time.Minute.Milliseconds()); err != nil {
		t.Fatal(err)
	}
}

func countRows(t *testing.T, h *handler, query string, args ...any) int {
	t.Helper()
	var n int
	if err := h.deps.DB.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// hk1: a start refused by a project mount check was left as an uncertain
// lease, a recovery left its lock "recovering", another profile's protocol
// lock expired, and the runner reconnected while the server stayed up. The
// reconnect confirms the cleanup, clears all of it, the standby starts at
// once and a new conversation starts.
func TestACPHK1QuarantineConvergesOnReconnect(t *testing.T) {
	delay := acpReconcileDelay
	acpReconcileDelay = time.Hour // only the reconnect may lift it here
	t.Cleanup(func() { acpReconcileDelay = delay })
	r := newStandbyRig(t, &fakeACPAdapter{})
	now := r.h.store.now().UnixMilli()
	space := r.agent.SpaceID
	// Written by this server process (it stayed up), before the reconnect.
	time.Sleep(2 * time.Millisecond)
	now = r.h.store.now().UnixMilli()
	if now <= r.m.startedMs {
		t.Fatal("fixture clock")
	}
	insertACPLease(t, r.h, space, workspaceIntent{PreviousStatus: "running", Uncertain: true, SharedProfile: "codex", LastError: `workspace subpath "Classworks" is not a real directory`}, now, now+20*time.Minute.Milliseconds())
	insertACPLock(t, r.h, space, "codex", "recovering", now-time.Minute.Milliseconds())
	insertACPLock(t, r.h, space, "opencode", "protocol", now-time.Hour.Milliseconds())
	r.setDefault(t, "codex", nil)
	r.waitStandby(t, r.key(""), "refused", func(e *acpStandby) bool { return e != nil && e.state == "unavailable" })
	alice := acpMCPUser(t, r.h)
	sess := r.newSession(t, alice.UserID, "")
	_, err := r.m.ensure(httpx.WithPrincipal(context.Background(), alice), "tenant", r.agent.ID, sess.ID)
	if class := acpStartFailure(err); class.code != acpAuthCodeCleanupPending {
		t.Fatalf("quarantined start: %v (%s)", err, class.code)
	}
	runner, err := r.h.hub.get("node")
	if err != nil {
		t.Fatal(err)
	}
	reconnected := time.Now()
	r.m.standbys().runnerConnected(runner) // the runner came back on a new connection
	if n := countRows(t, r.h, `SELECT COUNT(*) FROM computer_workspace_shared_leases WHERE space_id=?`, space); n != 0 {
		t.Fatalf("%d leases left", n)
	}
	if n := countRows(t, r.h, `SELECT COUNT(*) FROM acp_profile_auth_locks WHERE space_id=?`, space); n != 0 {
		t.Fatalf("%d locks left", n)
	}
	r.waitStandby(t, r.key(""), "started after the reconnect", ready)
	if waited := time.Since(reconnected); waited > acpStandbyMinBackoff {
		t.Fatalf("standby waited out its backoff: %v", waited)
	}
	other := r.newSession(t, alice.UserID, "")
	if _, err := r.m.ensure(httpx.WithPrincipal(context.Background(), alice), "tenant", r.agent.ID, other.ID); err != nil {
		t.Fatalf("new conversation after the reconnect: %v", err)
	}
}

// An old runner (no workspace.removeLabeled): the reconnect finds this
// process's adapter whose runtime was lost with the old connection, removes
// it through the binding one by one, confirms by listing again and then
// lifts the lease that runtime left.
func TestACPReconnectOldRunnerConverges(t *testing.T) {
	r := newDeviceTestRig(t)
	r.docker.Store(true)
	var mu sync.Mutex
	var stopped []string
	r.extra = func(method string, params map[string]any) (any, bool, error) {
		mu.Lock()
		defer mu.Unlock()
		switch method {
		case "workspace.removeLabeled":
			return nil, true, errors.New("unsupported workspace method")
		case "docker.list":
			if params["label"] != "zakura.purpose=acp-adapter" || slices.Contains(stopped, "lost") {
				return []map[string]any{}, true, nil
			}
			return []map[string]any{{"dockerId": "lost", "labels": map[string]any{"zakura.purpose": "acp-adapter", "zakura.space": r.space.ID, "zakura.tenant": "tenant", "zakura.session": "lost-session", acpInstanceLabel: acpProcessInstance}}}, true, nil
		case "docker.stop":
			stopped = append(stopped, params["id"].(string))
			return map[string]any{"ok": true}, true, nil
		}
		return nil, false, nil
	}
	r.h.acp = newACPRuntimeManager(r.h)
	t.Cleanup(r.h.acp.closeAll)
	runner, err := r.h.hub.get("node")
	if err != nil {
		t.Fatal(err)
	}
	info := *runner.info.Load()
	info.Capabilities = json.RawMessage(`{"host":true,"docker":true}`)
	runner.info.Store(&info)
	// The lost runtime: closed with the old stream, its cleanup unconfirmed.
	lost := &acpLiveRuntime{manager: r.h.acp, runner: runner, containerID: "lost", tenantID: "tenant", spaceID: r.space.ID, profileID: "codex", sid: "lost-session", done: make(chan struct{})}
	close(lost.done)
	lost.closeOne.Do(func() { lost.closeErr = errACPCleanupUnconfirmed }) // its close already ran and failed
	r.h.acp.mu.Lock()
	r.h.acp.runtimes["tenant\x00lost-session"] = lost
	r.h.acp.mu.Unlock()
	r.advance(time.Second)
	insertACPLease(t, r.h, r.space.ID, workspaceIntent{PreviousStatus: "running", Uncertain: true, SharedProfile: "codex", LastError: errACPCleanupUnconfirmed.Error()}, r.h.store.now().UnixMilli(), r.h.store.now().Add(20*time.Minute).UnixMilli())
	r.advance(time.Second)
	r.h.acp.standbys().runnerConnected(runner)
	mu.Lock()
	got := slices.Clone(stopped)
	mu.Unlock()
	if !slices.Equal(got, []string{"lost"}) {
		t.Fatalf("removed %v", got)
	}
	if n := countRows(t, r.h, `SELECT COUNT(*) FROM computer_workspace_shared_leases WHERE space_id=?`, r.space.ID); n != 0 {
		t.Fatal("lease of the lost runtime not lifted")
	}
	r.h.acp.mu.Lock()
	_, kept := r.h.acp.runtimes["tenant\x00lost-session"]
	r.h.acp.mu.Unlock()
	if kept {
		t.Fatal("confirmed runtime still joined by credential drains")
	}
	r.complete(t, r.start(t)) // a login is no longer refused as cleanup pending
}

// A start the runner refuses while validating the project mount, before any
// container exists, is a definitive failure: coded, and it leaves neither an
// uncertain lease nor an authentication lock behind.
func TestACPPreEffectMountFailureLeavesNoUncertainty(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	home := newACPHomeFixture()
	var mu sync.Mutex
	caps := map[string]any{"host": true, "privateHomeV1": true, "privateCreateV1": true, "privateAtomicFS": true, "filesystemNoFollowStat": true, "acpProjectMountV2": true}
	var created map[string]any
	h := builtinToolHarness(t, d, "rnr_acp-premount", func(method string, params map[string]any) (any, error) {
		mu.Lock()
		defer mu.Unlock()
		switch method {
		case "sys.info":
			return map[string]any{"storageRoot": "/srv/zakura", "capabilities": caps}, nil
		case "host.fs.reserveHome", "host.fs.checkHome", "host.fs.list", "host.fs.stat", "host.fs.read", "host.fs.write":
			return home.run(method, params)
		case "host.fs.mkdir":
			_, _ = home.run(method, params)
			return map[string]any{"abs": "/srv/zakura/workspace"}, nil
		case "docker.images":
			return []any{}, nil
		case "docker.pull":
			return nil, nil
		case "docker.create":
			created = params
			return nil, errors.New(`workspace subpath "projects/site" is not a real directory`)
		}
		return nil, errors.New("unexpected RPC " + method)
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
	session, err := h.store.CreateSession(context.Background(), "tenant", "", agent.ID, Session{Kind: "acp", Project: optionalString("site")})
	if err != nil {
		t.Fatal(err)
	}
	manager := &acpRuntimeManager{h: h}
	_, err = manager.start(context.Background(), "tenant", agent.ID, session.ID, "codex", "", session, map[string]any{"command": "adapter", "image": "fixture-adapter", "setup": acpSetup{ID: "codex", SetupMode: "oauth"}})
	var stopped acpStartStoppedError
	if err == nil || acpStartFailure(err).code != acpCodeProjectMount || !errors.As(err, &stopped) {
		t.Fatalf("refused mount: %v (%s)", err, acpStartFailure(err).code)
	}
	if created == nil {
		t.Fatal("fixture: create not attempted")
	}
	if n := countRows(t, h, `SELECT COUNT(*) FROM computer_workspace_shared_leases WHERE space_id=?`, space.ID); n != 0 {
		t.Fatal("refused mount left a lease")
	}
	if n := countRows(t, h, `SELECT COUNT(*) FROM acp_profile_auth_locks WHERE space_id=?`, space.ID); n != 0 {
		t.Fatal("refused mount left the authentication lock")
	}
}

// A project session works in /workspace/projects/<slug>: the directory is
// created through the workspace when missing, and an earlier
// /workspace/<slug> with content is reported, not moved.
func TestACPProjectDirCreatedAndLegacyReported(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	home := newACPHomeFixture()
	var mu sync.Mutex
	var created map[string]any
	var mkdirs []string
	h := builtinToolHarness(t, d, "rnr_acp-projectdir", func(method string, params map[string]any) (any, error) {
		mu.Lock()
		defer mu.Unlock()
		switch method {
		case "sys.info":
			return map[string]any{"storageRoot": "/srv/zakura", "capabilities": map[string]any{"host": true, "privateHomeV1": true, "privateCreateV1": true, "privateAtomicFS": true, "filesystemNoFollowStat": true, "acpProjectMountV2": true}}, nil
		case "host.fs.reserveHome", "host.fs.checkHome", "host.fs.list", "host.fs.stat", "host.fs.read", "host.fs.write":
			return home.run(method, params)
		case "host.fs.mkdir":
			mkdirs = append(mkdirs, params["path"].(string))
			_, _ = home.run(method, params)
			return map[string]any{"abs": "/srv/zakura/workspace"}, nil
		case "docker.images":
			return []any{}, nil
		case "docker.pull":
			return nil, nil
		case "docker.create":
			created = params
			return map[string]any{"dockerId": "adapter-1"}, nil
		case "docker.attach":
			return nil, errors.New("stop here")
		case "docker.stop":
			return map[string]any{"ok": true}, nil
		}
		return nil, errors.New("unexpected RPC " + method)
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
	session, err := h.store.CreateSession(context.Background(), "tenant", "", agent.ID, Session{Kind: "acp", Project: optionalString("site")})
	if err != nil {
		t.Fatal(err)
	}
	manager := &acpRuntimeManager{h: h}
	_, _ = manager.start(context.Background(), "tenant", agent.ID, session.ID, "codex", "", session, map[string]any{"command": "adapter", "image": "fixture-adapter", "setup": acpSetup{ID: "codex", SetupMode: "oauth"}})
	mu.Lock()
	if !home.dirs["/projects/site"] || !slices.Contains(mkdirs, "/projects/site") {
		t.Fatalf("project dir not created: %v", mkdirs)
	}
	scoped, _ := created["workspaceSubpaths"].([]any)
	if created["workingDir"] != "/workspace/projects/site" || len(scoped) == 0 || scoped[0] != "projects/site" {
		t.Fatalf("create %v %v", created["workingDir"], created["workspaceSubpaths"])
	}
	// The earlier ACP location still holds work; the project dir is empty.
	home.put("/site/notes.md", "earlier work")
	mu.Unlock()
	runner, err := h.hub.get("node")
	if err != nil {
		t.Fatal(err)
	}
	remote := &remoteWorkspace{runner: runner, spaceID: space.ID}
	legacy, err := prepareACPProjectDir(context.Background(), remote, "site")
	if err != nil || legacy != "/workspace/site" {
		t.Fatalf("legacy %q %v", legacy, err)
	}
	mu.Lock()
	home.put("/projects/site/README.md", "real project")
	mu.Unlock()
	if legacy, err = prepareACPProjectDir(context.Background(), remote, "site"); err != nil || legacy != "" {
		t.Fatalf("legacy reported for a project with content: %q %v", legacy, err)
	}
	// A project path that is a file is refused before anything starts.
	mu.Lock()
	home.put("/projects/file", "x")
	mu.Unlock()
	if _, err = prepareACPProjectDir(context.Background(), remote, "file"); acpStartFailure(err).code != acpCodeProjectMount {
		t.Fatalf("file as project: %v", err)
	}
}
