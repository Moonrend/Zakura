// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

func addACPMember(t *testing.T, h *handler, id string) httpx.Principal {
	t.Helper()
	now := runtimeTimeString(h.store.now())
	if _, err := h.deps.DB.Exec(`INSERT INTO users(id,email,password_hash,status,created_at,updated_at) VALUES(?,?,'unused','active',?,?)`, id, id+"@example.test", now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := h.deps.DB.Exec(`INSERT INTO tenant_memberships(id,tenant_id,user_id,role,status,created_at,updated_at) VALUES(?,'tenant',?,'member','active',?,?)`, "m-"+id, id, now, now); err != nil {
		t.Fatal(err)
	}
	return httpx.Principal{TenantID: "tenant", UserID: id, Role: "member"}
}

type standbyRig struct {
	m     *acpRuntimeManager
	h     *handler
	agent Agent
	fake  *fakeACPAdapter
}

func newStandbyRig(t *testing.T, fake *fakeACPAdapter) standbyRig {
	t.Helper()
	m, a, _ := acpAuthHarness(t, fake)
	m.h.acp = m
	t.Cleanup(m.closeAll)
	return standbyRig{m: m, h: m.h, agent: a, fake: fake}
}

func (r standbyRig) setDefault(t *testing.T, profile string, extra map[string]any) {
	t.Helper()
	codex := map[string]any{"enabled": true, "command": "fake-adapter"}
	for k, v := range extra {
		codex[k] = v
	}
	if err := r.h.saveSpaceACP(context.Background(), "tenant", r.agent.SpaceID, map[string]any{"defaultRuntime": profile, "agents": map[string]any{"codex": codex}}); err != nil {
		t.Fatal(err)
	}
}

func (r standbyRig) key(project string) acpStandbyKey {
	return acpStandbyKey{tenant: "tenant", space: r.agent.SpaceID, profile: "codex", actor: acpSpaceHomeActor(r.agent.SpaceID), project: project}
}

// waitStandby waits until the slot's entry satisfies ok.
func (r standbyRig) waitStandby(t *testing.T, key acpStandbyKey, what string, ok func(*acpStandby) bool) *acpLiveRuntime {
	t.Helper()
	pool := r.m.standbys()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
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

func ready(e *acpStandby) bool { return e != nil && e.rt != nil && e.state != "starting" }

func (r standbyRig) newSession(t *testing.T, user string, project string) Session {
	t.Helper()
	s := Session{Kind: "acp", Origin: raw(map[string]any{"acpProfileId": "codex"})}
	if project != "" {
		s.Project = &project
	}
	sess, err := r.h.store.CreateSession(context.Background(), "tenant", user, r.agent.ID, s)
	if err != nil {
		t.Fatal(err)
	}
	return sess
}

func (r standbyRig) count(method string) int {
	r.fake.mu.Lock()
	defer r.fake.mu.Unlock()
	n := 0
	for _, m := range r.fake.methods {
		if m == method {
			n++
		}
	}
	return n
}

func TestACPStandbySharedAdoptionRefillAndDefaultChange(t *testing.T) {
	r := newStandbyRig(t, &fakeACPAdapter{})
	alice := acpMCPUser(t, r.h)
	bob := addACPMember(t, r.h, "bob")
	r.setDefault(t, "codex", nil) // the default change itself preloads
	first := r.waitStandby(t, r.key(""), "started on default change", ready)
	if r.count("initialize") != 1 || r.count("session/new") != 0 || !first.standby.Load() {
		t.Fatalf("standby must stop after initialize: init=%d new=%d", r.count("initialize"), r.count("session/new"))
	}
	if view := r.m.standbys().ensure(context.Background(), "tenant", r.agent.SpaceID, ""); view["state"] != "ready" || view["profileId"] != "codex" {
		t.Fatalf("standby view %#v", view)
	}
	adopt := func(p httpx.Principal) *acpLiveRuntime {
		t.Helper()
		sess := r.newSession(t, p.UserID, "")
		rt, err := r.m.ensure(httpx.WithPrincipal(context.Background(), p), "tenant", r.agent.ID, sess.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !rt.adopted.Load() || rt.standby.Load() || rt.sid != sess.ID || rt.snapshot()["state"] != "idle" {
			t.Fatalf("not adopted: %#v", rt.snapshot())
		}
		r.m.mu.Lock()
		grant := r.m.mcpGrants[rt.mcpGrantHash]
		r.m.mu.Unlock()
		if grant == nil || grant.actor.UserID != p.UserID || grant.session != sess.ID || rt.mcpActor == nil || rt.mcpActor.UserID != p.UserID {
			t.Fatalf("MCP grant not bound to the adopting user: %#v", grant)
		}
		return rt
	}
	a := adopt(alice)
	if a != first {
		t.Fatal("alice did not adopt the standby")
	}
	second := r.waitStandby(t, r.key(""), "refilled", func(e *acpStandby) bool { return ready(e) && e.rt != first })
	// Any member's draft adopts the Space standby.
	if b := adopt(bob); b != second {
		t.Fatal("bob did not adopt the refilled standby")
	}
	third := r.waitStandby(t, r.key(""), "refilled again", func(e *acpStandby) bool { return ready(e) && e.rt != second })
	if r.count("session/new") != 2 {
		t.Fatalf("session/new %d", r.count("session/new"))
	}
	// Default away: standbys stop, conversations keep running.
	r.setDefault(t, acpZakuraRuntimeID, nil)
	r.waitStandby(t, r.key(""), "removed", func(e *acpStandby) bool { return e == nil })
	for deadline := time.Now().Add(3 * time.Second); !third.isClosed() && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
	}
	if !third.isClosed() || a.isClosed() {
		t.Fatal("wrong runtimes stopped on default change")
	}
	if view := r.m.standbys().ensure(context.Background(), "tenant", r.agent.SpaceID, ""); view["state"] != "none" {
		t.Fatalf("Zakura default view %#v", view)
	}
}

func TestACPStandbyRecyclesOnReconfigureAndKeepsTwoProjects(t *testing.T) {
	r := newStandbyRig(t, &fakeACPAdapter{})
	r.setDefault(t, "codex", nil)
	old := r.waitStandby(t, r.key(""), "started", ready)
	r.setDefault(t, "codex", map[string]any{"args": []any{"--changed"}})
	r.waitStandby(t, r.key(""), "recycled", func(e *acpStandby) bool { return ready(e) && e.rt != old })
	if !old.isClosed() {
		t.Fatal("reconfigured standby kept running")
	}
	pool := r.m.standbys()
	for _, project := range []string{"a", "b", "c"} {
		pool.ensure(context.Background(), "tenant", r.agent.SpaceID, project)
	}
	r.waitStandby(t, r.key("a"), "evicted", func(e *acpStandby) bool { return e == nil })
	r.waitStandby(t, r.key("b"), "kept", ready)
	cRT := r.waitStandby(t, r.key("c"), "kept", ready)
	if cRT.workingDir != "/workspace/projects/c" {
		t.Fatalf("project standby cwd %s", cRT.workingDir)
	}
	pool.ensure(context.Background(), "tenant", r.agent.SpaceID, "b") // b is newest now
	pool.ensure(context.Background(), "tenant", r.agent.SpaceID, "d")
	r.waitStandby(t, r.key("c"), "evicted (least recent)", func(e *acpStandby) bool { return e == nil })
	r.waitStandby(t, r.key("b"), "kept", ready)
	r.waitStandby(t, r.key(""), "whole workspace kept", ready)
}

func TestACPGrokStandbyLoginBeforeFirstMessage(t *testing.T) {
	for _, method := range []string{"grok.com", "cached_token"} {
		t.Run(method, func(t *testing.T) {
			fake := &fakeACPAdapter{}
			fake.onRPC = func(_ string, rpc map[string]any, send func(any)) bool {
				if rpc["method"] != "initialize" {
					return false
				}
				var defaultID any
				if method == "cached_token" {
					defaultID = method
				}
				send(acpInitializeReply(rpc, map[string]any{
					"_meta":             map[string]any{"defaultAuthMethodId": defaultID},
					"authMethods":       []any{map[string]any{"id": grokAccountMethod}},
					"agentCapabilities": map[string]any{"auth": map[string]any{}},
				}))
				return true
			}
			r := newStandbyRig(t, fake)
			profile := "grok.p-0123456789abcdef"
			setup := map[string]any{"enabled": true, "command": "fake-adapter", "setupMode": "oauth", "modelProvider": "native"}
			if err := r.h.saveSpaceACP(t.Context(), "tenant", r.agent.SpaceID, map[string]any{"defaultRuntime": profile, "agents": map[string]any{profile: setup}}); err != nil {
				t.Fatal(err)
			}
			key := r.key("")
			key.profile = profile
			r.waitStandby(t, key, "initialized", ready)
			view := r.m.standbys().ensure(t.Context(), "tenant", r.agent.SpaceID, "")
			status, _ := view["authStatus"].(map[string]any)
			want := method != "cached_token"
			if (view["reason"] == "login_required") != want || (status["state"] == "unauthenticated") != want || r.count("session/new") != 0 || r.count("authenticate") != 0 {
				t.Fatal(view)
			}
		})
	}
}

func TestACPStandbyLoginRequiredAndBackoff(t *testing.T) {
	timing := []time.Duration{acpStandbyMinBackoff, acpStandbyStableAfter}
	acpStandbyMinBackoff, acpStandbyStableAfter = 30*time.Millisecond, time.Minute
	t.Cleanup(func() { acpStandbyMinBackoff, acpStandbyStableAfter = timing[0], timing[1] })
	var mu sync.Mutex
	signedIn := false
	fake := &fakeACPAdapter{}
	fake.onRPC = func(_ string, rpc map[string]any, send func(any)) bool {
		switch rpc["method"] {
		case "initialize":
			send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "result": map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"auth": map[string]any{"status": map[string]any{}}}, "authMethods": []any{}}})
			return true
		case "auth/status":
			mu.Lock()
			state := map[bool]string{true: "authenticated", false: "unauthenticated"}[signedIn]
			mu.Unlock()
			send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "result": map[string]any{"state": state}})
			return true
		}
		return false
	}
	r := newStandbyRig(t, fake)
	r.setDefault(t, "codex", nil)
	r.waitStandby(t, r.key(""), "unavailable", func(e *acpStandby) bool { return e != nil && e.rt != nil && e.reason == "login_required" })
	view := r.m.standbys().ensure(context.Background(), "tenant", r.agent.SpaceID, "")
	if status, _ := view["authStatus"].(map[string]any); view["state"] != "unavailable" || view["reason"] != "login_required" || status["state"] != "unauthenticated" {
		t.Fatalf("login view %#v", view)
	}
	inits := r.count("initialize")
	time.Sleep(150 * time.Millisecond)
	if r.count("initialize") != inits {
		t.Fatal("login-required standby retried")
	}
	// A manager logs in: the standby restarts and becomes ready.
	mu.Lock()
	signedIn = true
	mu.Unlock()
	r.m.standbys().loginChanged("tenant", r.agent.SpaceID, "codex")
	rt := r.waitStandby(t, r.key(""), "ready after login", func(e *acpStandby) bool { return ready(e) && e.state == "ready" })
	// It dies: it is restarted after a backoff, and a quick crash grows it.
	fake.exit(rt.processID)
	next := r.waitStandby(t, r.key(""), "restarted", func(e *acpStandby) bool { return ready(e) && e.rt != rt })
	r.m.standbys().mu.Lock()
	failures := r.m.standbys().items[r.key("")].failures
	r.m.standbys().mu.Unlock()
	if failures < 1 || next == rt {
		t.Fatalf("backoff state failures=%d", failures)
	}
	if got := acpStandbyBackoff(4); got != 8*acpStandbyMinBackoff {
		t.Fatalf("backoff %v", got)
	}
	if acpStandbyBackoff(100) != acpStandbyMaxBackoff {
		t.Fatal("backoff is not capped")
	}
}

func TestACPStandbyReturnToPoolOnDiscard(t *testing.T) {
	fake := &fakeACPAdapter{}
	fake.onRPC = func(_ string, rpc map[string]any, send func(any)) bool {
		switch rpc["method"] {
		case "initialize":
			send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "result": map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"sessionCapabilities": map[string]any{"close": map[string]any{}}}, "authMethods": []any{}}})
			return true
		case "session/close":
			send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "result": map[string]any{}})
			return true
		}
		return false
	}
	r := newStandbyRig(t, fake)
	alice := acpMCPUser(t, r.h)
	r.setDefault(t, "codex", nil)
	r.waitStandby(t, r.key(""), "started", ready)
	sess := r.newSession(t, alice.UserID, "")
	rt, err := r.m.ensure(httpx.WithPrincipal(context.Background(), alice), "tenant", r.agent.ID, sess.ID)
	if err != nil || !rt.adopted.Load() {
		t.Fatal(err)
	}
	refill := r.waitStandby(t, r.key(""), "refilled", func(e *acpStandby) bool { return ready(e) && e.rt != rt })
	// Free the slot so the discarded draft is the one kept.
	pool := r.m.standbys()
	pool.mu.Lock()
	pool.items[r.key("")].rt = nil
	pool.mu.Unlock()
	_ = refill.close(nil)
	grant := rt.mcpGrantHash
	if !r.m.reclaimDraft("tenant", sess.ID) {
		t.Fatal("unused draft not reclaimed")
	}
	kept := r.waitStandby(t, r.key(""), "back in the pool", ready)
	if kept != rt || rt.isClosed() || !rt.standby.Load() || rt.acpSessionID != "" || !fake.has("session/close") || rt.mcpGrantHash != "" || grant == "" {
		t.Fatal("discarded draft not returned to the pool")
	}
	r.m.mu.Lock()
	_, stillMapped := r.m.runtimes["tenant\x00"+sess.ID]
	r.m.mu.Unlock()
	if stillMapped {
		t.Fatal("reclaimed runtime still bound to the deleted conversation")
	}
	// A prompted conversation is never reclaimed.
	other := r.newSession(t, alice.UserID, "")
	used, err := r.m.ensure(httpx.WithPrincipal(context.Background(), alice), "tenant", r.agent.ID, other.ID)
	if err != nil {
		t.Fatal(err)
	}
	used.prompted.Store(true)
	if r.m.reclaimDraft("tenant", other.ID) {
		t.Fatal("a used conversation went back to the pool")
	}
	// Let the refill started by that adoption settle before teardown.
	r.waitStandby(t, r.key(""), "refilled after the last adoption", func(e *acpStandby) bool { return ready(e) && e.rt != used })
}

func TestACPStandbyCap(t *testing.T) {
	r := newStandbyRig(t, &fakeACPAdapter{})
	pool := r.m.standbys()
	pool.perNode = 1
	r.setDefault(t, "codex", nil)
	r.waitStandby(t, r.key(""), "started", ready)
	pool.ensure(context.Background(), "tenant", r.agent.SpaceID, "p1")
	// The cap evicts the least recently used standby on the node.
	r.waitStandby(t, r.key(""), "evicted by the cap", func(e *acpStandby) bool { return e == nil })
	r.waitStandby(t, r.key("p1"), "admitted", ready)
}

// The orphan sweep removes labelled containers this process does not own.
func TestACPStandbyOrphanSweep(t *testing.T) {
	var mu sync.Mutex
	stopped := []string{}
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	h := builtinToolHarness(t, d, "rnr_acp_sweep", func(method string, params map[string]any) (any, error) {
		switch method {
		case "sys.info":
			return map[string]any{"storageRoot": "/srv/zakura", "capabilities": map[string]any{"host": true, "docker": true}}, nil
		case "docker.list":
			if params["label"] == "zakura.purpose=acp-login" {
				return []map[string]any{}, nil
			}
			if params["label"] != "zakura.purpose=acp-adapter" {
				return nil, errors.New("wrong label")
			}
			// An earlier instance's container, a live one of this process and
			// an unowned one of this process.
			mu.Lock()
			defer mu.Unlock()
			out := []map[string]any{}
			for _, c := range []map[string]any{
				{"dockerId": "orphan", "labels": map[string]any{"zakura.purpose": "acp-adapter", "zakura.space": "s", "zakura.tenant": "tenant", acpInstanceLabel: "earlier"}},
				{"dockerId": "owned", "labels": map[string]any{"zakura.purpose": "acp-adapter", "zakura.space": "s", "zakura.tenant": "tenant", acpInstanceLabel: acpProcessInstance}},
				{"dockerId": "mine", "labels": map[string]any{"zakura.purpose": "acp-adapter", "zakura.space": "s", "zakura.tenant": "tenant", acpInstanceLabel: acpProcessInstance}},
			} {
				if !slices.Contains(stopped, c["dockerId"].(string)) {
					out = append(out, c)
				}
			}
			return out, nil
		case "docker.stop":
			mu.Lock()
			stopped = append(stopped, params["id"].(string))
			mu.Unlock()
			return map[string]any{"ok": true}, nil
		}
		return nil, errors.New("unexpected " + method)
	})
	h.acp = newACPRuntimeManager(h)
	runner, err := h.hub.get("node")
	if err != nil {
		t.Fatal(err)
	}
	h.acp.mu.Lock()
	h.acp.runtimes["tenant\x00live"] = &acpLiveRuntime{containerID: "owned", runner: runner, done: make(chan struct{})}
	h.acp.mu.Unlock()
	h.acp.standbys().runnerConnected(runner)
	h.acp.mu.Lock()
	delete(h.acp.runtimes, "tenant\x00live")
	h.acp.mu.Unlock()
	mu.Lock()
	defer mu.Unlock()
	// "mine" belongs to this process but has no live owner (a lost or failed
	// runtime): removed too; the live runtime's container stays.
	slices.Sort(stopped)
	if !slices.Equal(stopped, []string{"mine", "orphan"}) {
		t.Fatalf("swept %v", stopped)
	}
}

func TestACPStandbyEndpointAndDraftAdoption(t *testing.T) {
	r := newStandbyRig(t, &fakeACPAdapter{})
	alice := acpMCPUser(t, r.h)
	call := func(handler http.HandlerFunc, path, body string, p httpx.Principal) (int, map[string]any) {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		route := chi.NewRouteContext()
		route.URLParams.Add("id", r.agent.ID)
		req = req.WithContext(context.WithValue(httpx.WithPrincipal(req.Context(), p), chi.RouteCtxKey, route))
		w := httptest.NewRecorder()
		handler(w, req)
		out := map[string]any{}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	if code, out := call(r.h.postACPStandby, "/", `{}`, alice); code != 200 || out["state"] != "none" {
		t.Fatalf("Zakura default: %d %#v", code, out)
	}
	r.setDefault(t, "codex", nil)
	r.waitStandby(t, r.key(""), "started", ready)
	if code, out := call(r.h.postACPStandby, "/", `{}`, alice); code != 200 || out["state"] != "ready" || out["profileId"] != "codex" {
		t.Fatalf("standby: %d %#v", code, out)
	}
	code, out := call(r.h.acpDraft, "/", `{"profileId":"codex"}`, alice)
	runtime, _ := out["runtime"].(map[string]any)
	if code != http.StatusCreated || out["adopted"] != true || runtime["state"] != "idle" || runtime["adopted"] != true {
		t.Fatalf("draft: %d %#v", code, out)
	}
}

func TestACPStandbyFirstViewWhileOffline(t *testing.T) {
	r := newStandbyRig(t, &fakeACPAdapter{})
	runner, err := r.h.hub.get("node")
	if err != nil {
		t.Fatal(err)
	}
	runner.close(errors.New("runner disconnected"))
	r.setDefault(t, "codex", nil)
	router := chi.NewRouter()
	r.h.registerACP(router)
	req := httptest.NewRequest(http.MethodPost, "/agents/"+r.agent.ID+"/acp/standby", strings.NewReader(`{"project":"fresh"}`))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req.WithContext(httpx.WithPrincipal(req.Context(), acpMCPUser(t, r.h))))
	var view map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &view) != nil || view["state"] != "unavailable" || view["reason"] != "node_offline" {
		t.Fatalf("first standby view: %d %s", w.Code, w.Body)
	}
}

func TestACPStandbyViewCanManageCapacityAndNoLockWait(t *testing.T) {
	r := newStandbyRig(t, &fakeACPAdapter{})
	alice := acpMCPUser(t, r.h)
	owner := httpx.Principal{TenantID: "tenant", UserID: "acp-user", Role: "owner"}
	r.setDefault(t, "codex", nil)
	r.waitStandby(t, r.key(""), "started", ready)
	post := func(p httpx.Principal, body string) map[string]any {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		route := chi.NewRouteContext()
		route.URLParams.Add("id", r.agent.ID)
		req = req.WithContext(context.WithValue(httpx.WithPrincipal(req.Context(), p), chi.RouteCtxKey, route))
		w := httptest.NewRecorder()
		r.h.postACPStandby(w, req)
		out := map[string]any{}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	if out := post(owner, `{}`); out["canManage"] != true || out["state"] != "ready" {
		t.Fatalf("owner view %#v", out)
	}
	if out := post(alice, `{}`); out["canManage"] != false {
		t.Fatalf("member view %#v", out)
	}
	// Adoption does not wait for another start's profile auth lock.
	exec, err := resolveACPHost(context.Background(), r.h, "tenant", r.agent.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.h.acquireACPTransientAuthLock(context.Background(), "tenant", r.agent.SpaceID, "codex", "protocol", "other-start", time.Minute, exec); err != nil {
		t.Fatal(err)
	}
	sess := r.newSession(t, alice.UserID, "")
	started := time.Now()
	rt, err := r.m.ensure(httpx.WithPrincipal(context.Background(), alice), "tenant", r.agent.ID, sess.ID)
	if err != nil || !rt.adopted.Load() || time.Since(started) > time.Second {
		t.Fatalf("adoption waited %v: %v", time.Since(started), err)
	}
	_ = r.h.releaseACPAuthLock(context.Background(), "tenant", r.agent.SpaceID, "codex", "other-start")
	// A full node reports capacity.
	r.m.standbys().perNode = 0
	r.m.standbys().ensure(context.Background(), "tenant", r.agent.SpaceID, "p1")
	r.waitStandby(t, r.key("p1"), "refused", func(e *acpStandby) bool { return e != nil && e.state == "unavailable" })
	if out := post(alice, `{"project":"p1"}`); out["state"] != "unavailable" || out["reason"] != acpStandbyCapacity {
		t.Fatalf("capacity view %#v", out)
	}
}
