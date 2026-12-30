// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
	"github.com/go-chi/chi/v5"
)

func TestACPSpaceLoginSharedByMembersKeysAndJobs(t *testing.T) {
	r := newDeviceTestRig(t)
	r.complete(t, r.start(t))
	space := r.home(t, "user:user", nil)
	if space.candidate || space.actor != acpSpaceHomeActor(r.space.ID) {
		t.Fatal("login not stored for the Space")
	}
	for _, principal := range []string{"user:other", "key:some-key", "session:background-job"} {
		if b := r.home(t, principal, nil); b.candidate || b.fs.home != space.fs.home || b.principal != principal {
			t.Fatalf("%s does not use the Space login", principal)
		}
	}
}

// personalize turns the current Space login into a personal login of user,
// the way homes were stored before logins belonged to the Space.
func personalize(t *testing.T, r *deviceTestRig, user string) string {
	t.Helper()
	ctx := context.Background()
	target, err := r.h.codexDeviceTarget(ctx, "tenant", r.space.ID, "codex")
	if err != nil {
		t.Fatal(err)
	}
	space := r.home(t, "user:"+user, nil)
	personalScope := r.h.acpHomeScope(target.runner, target.exec, "user:"+user, "codex", r.h.acpHomeMode(target.setup))
	raw, _, err := space.fs.read(ctx, acpManagedManifest)
	if err != nil {
		t.Fatal(err)
	}
	var record acpManagedRecord
	_ = json.Unmarshal(raw, &record)
	personalFS := space.fs
	personalFS.scope = "v2:" + personalScope + ":" + space.record.DirectoryID
	if err := personalFS.save(ctx, record); err != nil {
		t.Fatal(err)
	}
	sig := acpHomeMAC(r.h.deps.Secret, "active", personalScope, space.record.DirectoryID, space.record.LegacyDigest, space.record.ExpiresAt)
	if _, err := r.h.deps.DB.Exec(`UPDATE acp_active_homes SET scope_hash=?, signature=?, account_label='me' WHERE scope_hash=?`, personalScope, sig, space.record.ScopeHash); err != nil {
		t.Fatal(err)
	}
	if !r.home(t, "user:"+user, nil).candidate {
		t.Fatal("fixture: Space login still present")
	}
	return space.fs.home
}

func TestACPAdoptMinePersonalLogin(t *testing.T) {
	r := newDeviceTestRig(t)
	if r.h.acp == nil {
		r.h.acp = newACPRuntimeManager(r.h)
	}
	ctx := context.Background()
	target, err := r.h.codexDeviceTarget(ctx, "tenant", r.space.ID, "codex")
	if err != nil {
		t.Fatal(err)
	}
	account := acpAccountTarget{space: r.space, setup: target.setup, runner: target.runner, exec: target.exec, profile: "codex"}
	if err := r.h.adoptPersonalACPHome(ctx, account, "user:user", false); !errors.Is(err, errACPPersonalLoginMissing) {
		t.Fatalf("nothing to move: %v", err)
	}
	r.complete(t, r.start(t))
	mine := personalize(t, r, "user")
	if err := r.h.adoptPersonalACPHome(ctx, account, "user:user", false); err != nil {
		t.Fatal(err)
	}
	space := r.home(t, "user:other", nil)
	if space.candidate || space.fs.home != mine {
		t.Fatal("personal login not moved to the Space")
	}
	if _, label, ok := r.h.acpPublishedHome(ctx, space.record.ScopeHash); !ok || label != "me" {
		t.Fatal("account label not kept")
	}
	if err := r.h.adoptPersonalACPHome(ctx, account, "user:user", false); !errors.Is(err, errACPPersonalLoginMissing) {
		t.Fatalf("personal pointer kept: %v", err)
	}
	// A personal login while the Space already has a different one.
	mine = personalize(t, r, "user")
	r.complete(t, r.start(t)) // a manager signs the Space in again
	if err := r.h.adoptPersonalACPHome(ctx, account, "user:user", false); !errors.Is(err, errACPSpaceLoginExists) {
		t.Fatalf("Space login silently replaced: %v", err)
	}
	if err := r.h.adoptPersonalACPHome(ctx, account, "user:user", true); err != nil {
		t.Fatal(err)
	}
	if got := r.home(t, "user:user", nil); got.candidate || got.fs.home != mine {
		t.Fatal("replace did not move the personal login")
	}
}

func TestACPLoginChangesNeedManageRights(t *testing.T) {
	r := newDeviceTestRig(t)
	member := httpx.Principal{TenantID: "tenant", UserID: "member", Role: "member"}
	for name, handler := range map[string]http.HandlerFunc{
		"adopt-mine": r.h.adoptMyACPLogin, "device start": r.h.codexDeviceStart, "login start": r.h.startACPLoginSession,
		"logout": r.h.acpLogout, "authenticate": r.h.acpAuthenticate, "login terminal": r.h.acpTerminalTicket,
	} {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{}`))
		route := chi.NewRouteContext()
		route.URLParams.Add("spaceId", r.space.ID)
		route.URLParams.Add("profileId", "codex")
		req = req.WithContext(context.WithValue(httpx.WithPrincipal(req.Context(), member), chi.RouteCtxKey, route))
		w := httptest.NewRecorder()
		handler(w, req)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		if w.Code != http.StatusForbidden || out["code"] != "permission_denied" || out["permission"] != perm.AgentsManage {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	// Members still read the account.
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	route := chi.NewRouteContext()
	route.URLParams.Add("spaceId", r.space.ID)
	route.URLParams.Add("profileId", "codex")
	req = req.WithContext(context.WithValue(httpx.WithPrincipal(req.Context(), httpx.Principal{TenantID: "tenant", UserID: "user", Role: "owner"}), chi.RouteCtxKey, route))
	w := httptest.NewRecorder()
	r.h.getACPSpaceAccount(w, req)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if w.Code != 200 || out["state"] != "unauthenticated" || out["canManage"] != true || out["personalLoginAvailable"] != false {
		t.Fatalf("account: %d %s", w.Code, w.Body)
	}
	r.complete(t, r.start(t))
	w = httptest.NewRecorder()
	r.h.getACPSpaceAccount(w, req)
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if out["state"] == "unauthenticated" {
		t.Fatalf("account after login: %s", w.Body)
	}
}

// Two members start conversations at the same time on the shared login: both
// use the one Space home, serialized by the profile auth lock.
func TestACPSharedLoginConcurrentStarts(t *testing.T) {
	r := newDeviceTestRig(t)
	r.complete(t, r.start(t))
	r.adapter.Store(true)
	h := r.h
	h.acp = newACPRuntimeManager(h)
	defer h.acp.closeAll()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	a, err := h.store.CreateAgent(ctx, "tenant", Agent{Name: "A", SpaceID: r.space.ID})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	homes := make([]string, 2)
	errs := make([]error, 2)
	for i, user := range []string{"user", "other"} {
		s, err := h.store.CreateSession(ctx, "tenant", "", a.ID, Session{Kind: "acp", Origin: json.RawMessage(`{"acpProfileId":"codex"}`)})
		if err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			p := httpx.WithPrincipal(ctx, httpx.Principal{TenantID: "tenant", UserID: user, Role: "owner"})
			rt, err := h.acp.ensure(p, "tenant", a.ID, s.ID)
			errs[i] = err
			if err == nil && rt.homeBinding != nil {
				homes[i] = rt.homeBinding.fs.home
			}
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if homes[0] == "" || homes[0] != homes[1] {
		t.Fatalf("members used different homes: %v", homes)
	}
}

func TestACPStandbyStartsWhenRunnerConnects(t *testing.T) {
	r := newStandbyRig(t, &fakeACPAdapter{})
	r.setDefault(t, "codex", nil)
	r.waitStandby(t, r.key(""), "started", ready)
	// A restarted server: a fresh manager preloads when the node connects.
	fresh := newACPRuntimeManager(r.h)
	t.Cleanup(fresh.closeAll)
	runner, err := r.h.hub.get("node")
	if err != nil {
		t.Fatal(err)
	}
	fresh.standbys().runnerConnected(runner)
	pool := fresh.standbys()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		pool.mu.Lock()
		e := pool.items[r.key("")]
		ok := ready(e)
		pool.mu.Unlock()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("no standby after the runner connected")
		}
	}
}

func TestACPSpaceLogout(t *testing.T) {
	r := newDeviceTestRig(t)
	r.complete(t, r.start(t))
	r.adapter.Store(true)
	h := r.h
	h.acp = newACPRuntimeManager(h)
	defer h.acp.closeAll()
	call := func(p httpx.Principal) (int, map[string]any) {
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		route := chi.NewRouteContext()
		route.URLParams.Add("spaceId", r.space.ID)
		route.URLParams.Add("profileId", "codex")
		req = req.WithContext(context.WithValue(httpx.WithPrincipal(req.Context(), p), chi.RouteCtxKey, route))
		w := httptest.NewRecorder()
		h.logoutACPSpaceAccount(w, req)
		out := map[string]any{}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	owner := httpx.Principal{TenantID: "tenant", UserID: "user", Role: "owner"}
	if code, out := call(httpx.Principal{TenantID: "tenant", UserID: "member", Role: "member"}); code != 403 || out["code"] != "permission_denied" {
		t.Fatalf("member: %d %#v", code, out)
	}
	// A member's running turn blocks the logout.
	ctx := httpx.WithPrincipal(context.Background(), owner)
	a, err := h.store.CreateAgent(ctx, "tenant", Agent{Name: "A", SpaceID: r.space.ID})
	if err != nil {
		t.Fatal(err)
	}
	s, err := h.store.CreateSession(ctx, "tenant", "", a.ID, Session{Kind: "acp", Origin: json.RawMessage(`{"acpProfileId":"codex"}`)})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := h.acp.ensure(ctx, "tenant", a.ID, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	home := rt.homeBinding.fs.home
	rt.mu.Lock()
	rt.currentRunID = "busy-run"
	rt.mu.Unlock()
	if code, out := call(owner); code != http.StatusConflict || out["code"] != acpAuthCodeTurnRunning || out["error"] != "Agent 正在运行，结束后再退出登录。" {
		t.Fatalf("busy: %d %#v", code, out)
	}
	rt.mu.Lock()
	rt.currentRunID = ""
	rt.mu.Unlock()
	if code, out := call(owner); code != 200 || out["ok"] != true || out["state"] != "unauthenticated" {
		t.Fatalf("logout: %d %#v", code, out)
	}
	if b := r.home(t, "user:other", nil); !b.candidate || b.fs.home == home {
		t.Fatal("Space login still published")
	}
	if !rt.isClosed() {
		t.Fatal("running adapter kept the signed-out login")
	}
	if code, out := call(owner); code != 200 || out["state"] != "unauthenticated" {
		t.Fatalf("idempotent logout: %d %#v", code, out)
	}
}
