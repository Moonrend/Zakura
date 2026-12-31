// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	protocol "github.com/Moonrend/Zakura/apps/agent/workspace"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

// standbyOf waits for the Space's no-project standby to satisfy ok.
func standbyOf(t *testing.T, m *acpRuntimeManager, space string, what string, ok func(*acpStandby) bool) *acpLiveRuntime {
	t.Helper()
	key := acpStandbyKey{tenant: "tenant", space: space, profile: "codex", actor: acpSpaceHomeActor(space)}
	pool := m.standbys()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		pool.mu.Lock()
		e := pool.items[key]
		good := ok(e)
		var rt *acpLiveRuntime
		if e != nil {
			rt = e.rt
		}
		pool.mu.Unlock()
		if good {
			return rt
		}
	}
	t.Fatalf("standby never %s", what)
	return nil
}

// A login stops the idle standby and an unused draft itself, waits for them
// to exit, then proceeds; the standby comes back once the login is done.
func TestACPDeviceLoginWhileStandbyRuns(t *testing.T) {
	r := newDeviceTestRig(t)
	r.complete(t, r.start(t))
	r.adapter.Store(true)
	h := r.h
	h.acp = newACPRuntimeManager(h)
	defer h.acp.closeAll()
	ctx := httpx.WithPrincipal(context.Background(), httpx.Principal{TenantID: "tenant", UserID: "user", Role: "owner"})
	a, err := h.store.CreateAgent(ctx, "tenant", Agent{Name: "A", SpaceID: r.space.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.saveSpaceACP(ctx, "tenant", r.space.ID, map[string]any{"defaultRuntime": "codex", "agents": map[string]any{"codex": map[string]any{"enabled": true, "setupMode": "oauth", "modelProvider": "native"}}}); err != nil {
		t.Fatal(err)
	}
	h.acp.standbys().ensure(ctx, "tenant", r.space.ID, "")
	before := standbyOf(t, h.acp, r.space.ID, "ready", ready)
	// An unused draft (adopts the standby; a refill starts).
	s, err := h.store.CreateSession(ctx, "tenant", "user", a.ID, Session{Kind: "acp", Origin: json.RawMessage(`{"acpProfileId":"codex"}`)})
	if err != nil {
		t.Fatal(err)
	}
	draft, err := h.acp.ensure(ctx, "tenant", a.ID, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	attempt, err := h.startDeviceLogin(context.Background(), "user", "tenant", r.space.ID, "codex", true) // sign in again
	if err != nil {
		t.Fatalf("login refused while only idle adapters ran: %v", err)
	}
	if !before.isClosed() || !draft.isClosed() {
		t.Fatal("idle standby or draft kept the old login")
	}
	r.complete(t, attempt)
	after := standbyOf(t, h.acp, r.space.ID, "back after the login", func(e *acpStandby) bool { return ready(e) && e.rt != before && e.rt != draft })
	if after.isClosed() {
		t.Fatal("standby not running after the login")
	}
}

// A member's running turn is the one thing that blocks a login or logout,
// and the answer says so.
func TestACPLoginWhileTurnRunsIsCodedBusy(t *testing.T) {
	r := newDeviceTestRig(t)
	r.complete(t, r.start(t))
	r.adapter.Store(true)
	h := r.h
	h.acp = newACPRuntimeManager(h)
	defer h.acp.closeAll()
	ctx := httpx.WithPrincipal(context.Background(), httpx.Principal{TenantID: "tenant", UserID: "user", Role: "member"})
	a, err := h.store.CreateAgent(ctx, "tenant", Agent{Name: "A", SpaceID: r.space.ID})
	if err != nil {
		t.Fatal(err)
	}
	s, err := h.store.CreateSession(ctx, "tenant", "user", a.ID, Session{Kind: "acp", Origin: json.RawMessage(`{"acpProfileId":"codex"}`)})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := h.acp.ensure(ctx, "tenant", a.ID, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	rt.mu.Lock()
	rt.currentRunID = "member-turn"
	rt.mu.Unlock()
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	route := chi.NewRouteContext()
	route.URLParams.Add("spaceId", r.space.ID)
	route.URLParams.Add("profileId", "codex")
	req = req.WithContext(context.WithValue(httpx.WithPrincipal(req.Context(), httpx.Principal{TenantID: "tenant", UserID: "user", Role: "owner"}), chi.RouteCtxKey, route))
	w := httptest.NewRecorder()
	h.codexDeviceStart(w, req)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if w.Code != http.StatusConflict || out["code"] != acpAuthCodeTurnRunning || out["error"] != "Agent 正在运行，结束后再登录。" {
		t.Fatalf("login during a turn: %d %s", w.Code, w.Body)
	}
	if rt.isClosed() {
		t.Fatal("the running turn was interrupted")
	}
	rt.mu.Lock()
	rt.currentRunID = ""
	rt.mu.Unlock()
}

func insertUncertainACPLease(t *testing.T, h *handler, space string, updatedAt int64) {
	t.Helper()
	intent, _ := json.Marshal(workspaceIntent{PreviousStatus: "running", Uncertain: true, SharedProfile: "codex", LastError: "ACP initialize: context canceled"})
	if _, err := h.deps.DB.Exec(`INSERT INTO computer_workspace_shared_leases(token,space_id,tenant_id,operation,expires_at,intent_json,updated_at,workspace_generation) VALUES(?,?,?,?,?,?,?,0)`,
		h.store.id(), space, "tenant", "configuring", updatedAt+20*60*1000, string(intent), updatedAt); err != nil {
		t.Fatal(err)
	}
}

func uncertainACPLeases(t *testing.T, h *handler, space string) int {
	t.Helper()
	var n int
	if err := h.deps.DB.QueryRow(`SELECT COUNT(*) FROM computer_workspace_shared_leases WHERE space_id=? AND intent_json LIKE '%"uncertain":true%'`, space).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A dev restart leaves the previous process's adapters and a cancelled
// start's uncertain intent. When the node connects, the sweep removes the
// earlier instance's containers, lifts the quarantine, and a login works.
func TestACPLoginAfterServerRestart(t *testing.T) {
	r := newDeviceTestRig(t)
	r.docker.Store(true)
	var mu sync.Mutex
	var stopped []string
	containers := []map[string]any{
		{"dockerId": "previous-standby", "labels": map[string]any{"zakura.purpose": "acp-adapter", "zakura.space": r.space.ID, "zakura.tenant": "tenant", acpStandbyLabel: "v1", acpInstanceLabel: "previous-process"}},
		{"dockerId": "previous-chat", "labels": map[string]any{"zakura.purpose": "acp-adapter", "zakura.space": r.space.ID, "zakura.tenant": "tenant"}},
		{"dockerId": "previous-login", "labels": map[string]any{"zakura.purpose": "acp-login", "zakura.space": r.space.ID, "zakura.tenant": "tenant", acpInstanceLabel: "previous-process"}},
		{"dockerId": "this-process", "labels": map[string]any{"zakura.purpose": "acp-adapter", "zakura.space": r.space.ID, "zakura.tenant": "tenant", acpInstanceLabel: acpProcessInstance}},
	}
	r.extra = func(method string, params map[string]any) (any, bool, error) {
		mu.Lock()
		defer mu.Unlock()
		switch method {
		case "docker.list":
			out := []map[string]any{}
			for _, c := range containers {
				if !slices.Contains(stopped, c["dockerId"].(string)) && params["label"] == "zakura.purpose="+c["labels"].(map[string]any)["zakura.purpose"].(string) {
					out = append(out, c)
				}
			}
			return out, true, nil
		case "docker.stop":
			if params["remove"] != true {
				return nil, true, errors.New("not removed")
			}
			stopped = append(stopped, params["id"].(string))
			return map[string]any{"ok": true}, true, nil
		}
		return nil, false, nil
	}
	insertUncertainACPLease(t, r.h, r.space.ID, r.h.store.now().UnixMilli()-time.Minute.Milliseconds())
	r.h.acp = newACPRuntimeManager(r.h) // the restarted server
	t.Cleanup(r.h.acp.closeAll)
	if _, err := r.h.startACPDeviceAttempt(context.Background(), "user", "tenant", r.space.ID, "codex"); !errors.Is(err, errACPProfileQuarantined) {
		t.Fatalf("fixture: profile not quarantined: %v", err)
	}
	runner, err := r.h.hub.get("node")
	if err != nil {
		t.Fatal(err)
	}
	info := *runner.info.Load()
	info.Capabilities = json.RawMessage(`{"host":true,"docker":true}`)
	runner.info.Store(&info)
	r.h.acp.standbys().runnerConnected(runner)
	mu.Lock()
	slices.Sort(stopped)
	got := slices.Clone(stopped)
	mu.Unlock()
	// "this-process" has no live owner in this (fresh) process: removed too.
	if !slices.Equal(got, []string{"previous-chat", "previous-login", "previous-standby", "this-process"}) {
		t.Fatalf("swept %v", got)
	}
	if uncertainACPLeases(t, r.h, r.space.ID) != 0 {
		t.Fatal("quarantine of the earlier instance not lifted")
	}
	r.complete(t, r.start(t))
}

// An unconfirmed cleanup of this process answers acp_cleanup_pending, and a
// background reconcile confirms it so that the retry works.
func TestACPLoginCleanupPendingConverges(t *testing.T) {
	delay := acpReconcileDelay
	acpReconcileDelay = 10 * time.Millisecond
	t.Cleanup(func() { acpReconcileDelay = delay })
	r := newDeviceTestRig(t)
	r.docker.Store(true)
	r.extra = func(method string, params map[string]any) (any, bool, error) {
		if method == "docker.list" {
			return []map[string]any{}, true, nil
		}
		return nil, false, nil
	}
	r.h.acp = newACPRuntimeManager(r.h)
	t.Cleanup(r.h.acp.closeAll)
	if _, err := r.h.store.CreateAgent(context.Background(), "tenant", Agent{Name: "A", SpaceID: r.space.ID}); err != nil {
		t.Fatal(err)
	}
	r.advance(time.Second)
	insertUncertainACPLease(t, r.h, r.space.ID, r.h.store.now().UnixMilli())
	r.advance(acpCleanupSettle + time.Second)
	_, err := r.h.startACPDeviceAttempt(context.Background(), "user", "tenant", r.space.ID, "codex")
	status, code, text := classifyACPAuthError(err, "")
	if status != http.StatusConflict || code != acpAuthCodeCleanupPending || text != "正在清理上一次的 Agent 进程，请稍后重试。" {
		t.Fatalf("pending cleanup answered %d %s %s (%v)", status, code, text, err)
	}
	for deadline := time.Now().Add(5 * time.Second); uncertainACPLeases(t, r.h, r.space.ID) != 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("cleanup never confirmed")
		}
	}
	r.complete(t, r.start(t)) // 重试
}

// Shutdown removes this process's containers in one batch per runner and
// workspace instance while the sockets are open, and gives up at its budget.
func TestACPShutdownCleanupBatchesByInstance(t *testing.T) {
	for _, mode := range []string{"batch", "old-runner", "hung-runner"} {
		t.Run(mode, func(t *testing.T) {
			var mu sync.Mutex
			calls := map[string][]map[string]any{}
			hang := make(chan struct{})
			d := testDeps(t)
			seedTenant(t, d, "tenant")
			h := builtinToolHarness(t, d, "rnr_acp_shutdown", func(method string, params map[string]any) (any, error) {
				mu.Lock()
				calls[method] = append(calls[method], params)
				mu.Unlock()
				switch method {
				case "sys.info":
					return map[string]any{"storageRoot": "/srv/zakura", "capabilities": map[string]any{"host": true, "docker": true}}, nil
				case "workspace.removeLabeled":
					switch mode {
					case "old-runner":
						return nil, errors.New("unsupported workspace method")
					case "hung-runner":
						<-hang
					}
					return map[string]any{"removed": 2, "remaining": 0}, nil
				case "docker.stop":
					return map[string]any{"ok": true}, nil
				}
				return nil, errors.New("unexpected " + method)
			})
			h.acp = newACPRuntimeManager(h)
			t.Cleanup(h.acp.closeAll)
			runner, err := h.hub.get("node")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				// Answer the hung call before the harness closes: the runner
				// answers in order, so a later call returns after it.
				close(hang)
				_ = runner.call(context.Background(), "sys.info", map[string]any{}, nil)
			})
			remote := func(instance string) *remoteWorkspace {
				return &remoteWorkspace{runner: runner, workspace: &protocol.Binding{Target: protocol.Target{InstanceID: instance}}}
			}
			h.acp.mu.Lock()
			for i, rt := range []*acpLiveRuntime{
				{runner: runner, remote: remote("one"), containerID: "a"},
				{runner: runner, remote: remote("one"), containerID: "b"},
				{runner: runner, remote: remote("two"), containerID: "c"},
				{runner: runner, containerID: "legacy"},
			} {
				rt.done = make(chan struct{})
				h.acp.runtimes["tenant\x00"+strconv.Itoa(i)] = rt
			}
			h.acp.mu.Unlock()
			t.Cleanup(func() { // fixtures, not real adapters: nothing to close
				h.acp.mu.Lock()
				h.acp.runtimes = map[string]*acpLiveRuntime{}
				h.acp.mu.Unlock()
			})
			budget := time.Second
			if mode == "hung-runner" {
				budget = 200 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(context.Background(), budget)
			defer cancel()
			started := time.Now()
			h.acp.shutdown(ctx)
			if elapsed := time.Since(started); elapsed > budget+100*time.Millisecond {
				t.Fatalf("shutdown cleanup took %v", elapsed)
			}
			h.acp.mu.Lock()
			stopped := h.acp.stopped
			h.acp.mu.Unlock()
			if !stopped {
				t.Fatal("new starts still admitted")
			}
			if mode == "hung-runner" {
				return // gave up at the budget; the reconnect sweep takes over
			}
			mu.Lock()
			defer mu.Unlock()
			batches := calls["workspace.removeLabeled"]
			instances := []string{}
			for _, p := range batches {
				if p["label"] != acpInstanceLabel+"="+acpProcessInstance {
					t.Fatalf("batch selects %v", p["label"])
				}
				instances = append(instances, p["workspace"].(map[string]any)["target"].(map[string]any)["instanceId"].(string))
			}
			slices.Sort(instances)
			if !slices.Equal(instances, []string{"one", "two"}) {
				t.Fatalf("batches %v", instances)
			}
			stops := []string{}
			for _, p := range calls["docker.stop"] {
				stops = append(stops, p["id"].(string))
			}
			slices.Sort(stops)
			want := []string{"legacy"}
			if mode == "old-runner" {
				want = []string{"a", "b", "c", "legacy"} // one by one through the binding
			}
			if !slices.Equal(stops, want) {
				t.Fatalf("stops %v", stops)
			}
		})
	}
}

// An earlier process that died holding a profile lease leaves it expired but
// never released; it blocks workspace stop, start and migration. Once the
// node's sweep confirms that process's containers are gone it is released.
// A live lease, and an uncertain lease without a profile, are left alone.
func TestACPAbandonedProfileLeaseReleased(t *testing.T) {
	r := newDeviceTestRig(t)
	now := r.h.store.now().UnixMilli()
	insert := func(intent workspaceIntent, updated, expires int64) string {
		raw, _ := json.Marshal(intent)
		token := r.h.store.id()
		if _, err := r.h.deps.DB.Exec(`INSERT INTO computer_workspace_shared_leases(token,space_id,tenant_id,operation,expires_at,intent_json,updated_at,workspace_generation) VALUES(?,?,?,?,?,?,?,0)`, token, r.space.ID, "tenant", "configuring", expires, string(raw), updated); err != nil {
			t.Fatal(err)
		}
		return token
	}
	abandoned := insert(workspaceIntent{PreviousStatus: "running", SharedProfile: "codex"}, now-time.Hour.Milliseconds(), now-time.Minute.Milliseconds())
	live := insert(workspaceIntent{PreviousStatus: "running", SharedProfile: "codex"}, now-time.Minute.Milliseconds(), now+time.Minute.Milliseconds())
	unbound := insert(workspaceIntent{PreviousStatus: "running", Uncertain: true, LastError: "shared workspace write outcome is unknown"}, now-time.Hour.Milliseconds(), now+time.Minute.Milliseconds())
	r.h.acp = newACPRuntimeManager(r.h)
	t.Cleanup(r.h.acp.closeAll)
	if _, err := r.h.acquireSpaceWorkspace(context.Background(), "tenant", r.space.ID, "stopping", false, nil); err == nil {
		t.Fatal("fixture: workspace lifecycle not blocked")
	}
	runner, err := r.h.hub.get("node")
	if err != nil {
		t.Fatal(err)
	}
	r.h.acp.standbys().runnerConnected(runner)
	left := map[string]bool{}
	rows, err := r.h.deps.DB.Query(`SELECT token FROM computer_workspace_shared_leases WHERE space_id=?`, r.space.ID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var token string
		_ = rows.Scan(&token)
		left[token] = true
	}
	_ = rows.Close()
	if left[abandoned] || !left[live] || !left[unbound] {
		t.Fatalf("leases left %v (abandoned %s, live %s, unbound %s)", left, abandoned, live, unbound)
	}
}
