// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

// Exercise real routes, ownership checks, supervisor admission and DB leases
// against a local runner. No OAuth provider or production node is contacted.
type loginSessionRig struct {
	h     *handler
	base  string
	key   acpLoginScope
	actor httpx.Principal
}

func newLoginSessionRig(t *testing.T, fake *fakeACPAdapter) *loginSessionRig {
	t.Helper()
	manager, agent, session := acpAuthHarness(t, fake)
	manager.h.acp = manager
	return &loginSessionRig{
		h:     manager.h,
		base:  "/agents/" + agent.ID + "/sessions/" + session.ID + "/acp/",
		key:   acpLoginScope{tenant: "tenant", user: "user", space: agent.SpaceID, agent: agent.ID, sid: session.ID},
		actor: httpx.Principal{TenantID: "tenant", UserID: "user", Role: "owner"},
	}
}

func (rig *loginSessionRig) post(t *testing.T, path, body string, status int) *httptest.ResponseRecorder {
	t.Helper()
	router := chi.NewRouter()
	rig.h.registerACPLogin(router)
	req := httptest.NewRequest(http.MethodPost, rig.base+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	ctx, cancel := context.WithTimeout(httpx.WithPrincipal(req.Context(), rig.actor), 5*time.Second)
	defer cancel()
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req.WithContext(ctx))
	if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%s: status=%d, cache=%q", path, w.Code, w.Header().Get("Cache-Control"))
	}
	return w
}

func (rig *loginSessionRig) login(t *testing.T, action, value string) acpDevicePublic {
	t.Helper()
	field := "attemptId"
	if action == "start" {
		field = "methodId"
	}
	body, _ := json.Marshal(map[string]string{field: value})
	w := rig.post(t, "login/"+action, string(body), 200)
	var result acpDevicePublic
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.AttemptID == "" || result.Status == "" {
		t.Fatalf("invalid %s response: %v", action, err)
	}
	if result.Status != "pending" && (result.UserCode != "" || result.VerificationURI != "") {
		t.Fatalf("terminal %s response retained a device challenge", action)
	}
	return result
}

func (rig *loginSessionRig) settled(t *testing.T, view acpDevicePublic) acpDevicePublic {
	t.Helper()
	if view.Status != "pending" {
		return view
	}
	rig.h.logins.Lock()
	attempt := rig.h.logins.items[rig.key]
	rig.h.logins.Unlock()
	if attempt == nil {
		t.Fatal("pending login not registered")
	}
	select {
	case <-attempt.done:
	case <-time.After(5 * time.Second):
		t.Fatal("authentication did not settle")
	}
	return rig.login(t, "poll", view.AttemptID)
}

func TestACPLoginReplacementIsScopedToProfile(t *testing.T) {
	var reg acpLoginRegistry
	key := acpProfileKey{"tenant", "space", "codex"}
	ctx := context.Background()
	for _, other := range []acpProfileKey{{"other", "space", "codex"}, {"tenant", "other", "codex"}, {"tenant", "space", "grok"}} {
		work, finish, err := reg.claim(ctx, other, false)
		if err != nil {
			t.Fatal(err)
		}
		defer finish()
		defer func() {
			if work.Err() != nil {
				t.Errorf("unrelated login was cancelled: %v", other)
			}
		}()
	}
	old, finish, err := reg.claim(ctx, key, false)
	if err != nil {
		t.Fatal(err)
	}
	context.AfterFunc(old, finish)
	next, release, err := reg.claim(ctx, key, false)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if old.Err() == nil || next.Err() != nil || !replacingACPLogin(next, key) {
		t.Fatal("replacement did not retain exclusive ownership")
	}
}

func TestACPLoginSessionDeadlineHidesChallengeDuringCleanup(t *testing.T) {
	key := acpLoginScope{tenant: "tenant", user: "user", sid: "sid"}
	s := &acpLoginSession{
		deadline: time.Now().Add(-time.Second),
		view:     acpDevicePublic{AttemptID: "expired", Status: acpLoginPending, UserCode: "stale", VerificationURI: "stale"},
	}
	reg := acpLoginRegistry{items: map[acpLoginScope]*acpLoginSession{key: s}}
	view := reg.lookup(key, "expired", false)
	if view.Status != acpLoginUnknown || view.Code != acpAuthCodeTimeout || view.UserCode != "" || view.VerificationURI != "" {
		t.Fatal("expired login remained pending or exposed its challenge")
	}
	if reg.items[key] != s || s.view.Status != acpLoginPending {
		t.Fatal("expiry admitted a new writer before cleanup")
	}
	s.view = acpDevicePublic{AttemptID: "expired", Status: acpLoginError, Code: acpAuthCodeFailed}
	if reg.lookup(key, "expired", false).Code != acpAuthCodeFailed {
		t.Fatal("expiry hid the worker's final result")
	}
}

func TestACPLoginSessionNewStartStopsPreviousAndPreservesScope(t *testing.T) {
	var calls atomic.Int32
	answer := make(chan func(), 1)
	fake := &fakeACPAdapter{onRPC: func(_ string, rpc map[string]any, send func(any)) bool {
		if rpc["method"] != "authenticate" {
			return false
		}
		calls.Add(1)
		answer <- func() { send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "result": map[string]any{}}) }
		return true
	}}
	rig := newLoginSessionRig(t, fake)
	started := time.Now()
	view := rig.login(t, "start", "login")
	if view.Status != "pending" || view.Interval != 2 || time.Since(started) > 3*time.Second {
		t.Fatalf("start waited for confirmation: status=%s code=%s", view.Status, view.Code)
	}
	var reply func()
	select {
	case reply = <-answer:
	case <-time.After(3 * time.Second):
		t.Fatal("missing authenticate RPC")
	}
	assertACPInfrastructureClaims(t, rig.h, rig.key.space, true)
	old := view
	view = rig.login(t, "start", "login")
	if view.AttemptID == old.AttemptID || view.Status != "pending" {
		t.Fatalf("repeat start did not replace the blocked request: %+v", view)
	}
	reply() // A late reply and cancellation of the old ID cannot finish the new login.
	rig.login(t, "cancel", old.AttemptID)
	select {
	case reply = <-answer:
	case <-time.After(3 * time.Second):
		t.Fatal("missing replacement authenticate RPC")
	}
	foreign := *rig
	foreign.actor.UserID = "another-user"
	for _, action := range []string{"poll", "cancel"} {
		if foreign.login(t, action, view.AttemptID).Status != "unknown" {
			t.Fatal("cross-user attempt was visible")
		}
	}
	fresh := *rig
	fresh.h = &handler{deps: rig.h.deps, store: rig.h.store}
	if fresh.login(t, "poll", view.AttemptID).Status != "unknown" {
		t.Fatal("a restarted handler must not infer a pending attempt from a lock")
	}
	if rig.login(t, "poll", view.AttemptID).Status != "pending" || calls.Load() != 2 {
		t.Fatal("stale attempt or poll changed the replacement login")
	}
	reply()
	if final := rig.settled(t, view); final.Status != "success" {
		t.Fatalf("expected success after browser disconnect: %s/%s", final.Status, final.Code)
	}
	if rig.login(t, "cancel", view.AttemptID).Status != "success" {
		t.Fatal("late cancel overwrote a successful result")
	}
	assertACPInfrastructureClaims(t, rig.h, rig.key.space, false)
}

func TestACPLoginSessionRejectedRetryAndAccount(t *testing.T) {
	var calls atomic.Int32
	fake := &fakeACPAdapter{requireAuth: true, onRPC: func(_ string, rpc map[string]any, send func(any)) bool {
		if rpc["method"] != "authenticate" || calls.Add(1) != 1 {
			return false
		}
		send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "error": map[string]any{"code": -32603, "message": "denied token=private-example"}})
		return true
	}}
	rig := newLoginSessionRig(t, fake)
	rig.post(t, "login/start", `{}`, 400)
	rig.post(t, "login/poll", `{}`, 400)
	denied := *rig
	denied.actor.APIKey = true
	denied.post(t, "login/start", `{"methodId":"login"}`, 404)
	denied.post(t, "account", "", 404)
	if v := rig.settled(t, rig.login(t, "start", "tty")); v.Status != "error" || calls.Load() != 0 {
		t.Fatal("terminal login sent to the protocol adapter")
	}
	if v := rig.settled(t, rig.login(t, "start", "login")); v.Status != "error" || v.Code != "auth_failed" || strings.Contains(v.Error, "private-example") {
		t.Fatalf("rejection not definite or not redacted: %s/%s", v.Status, v.Code)
	}
	assertACPInfrastructureClaims(t, rig.h, rig.key.space, false)
	if !strings.Contains(rig.post(t, "account", "", 200).Body.String(), `"signedIn":false`) {
		t.Fatal("runtime auth_required not reflected in account")
	}
	if v := rig.settled(t, rig.login(t, "start", "login")); v.Status != "success" || calls.Load() != 2 {
		t.Fatalf("retry failed: %s/%s", v.Status, v.Code)
	}
	if !strings.Contains(rig.post(t, "account", "", 200).Body.String(), `"signedIn":true`) || fake.has("session/prompt") {
		t.Fatal("live account did not reflect authentication or check sent a model turn")
	}
	assertACPInfrastructureClaims(t, rig.h, rig.key.space, false)
}

func TestACPLoginSessionReopenFailureReleasesConfirmedWriter(t *testing.T) {
	var opens atomic.Int32
	fake := &fakeACPAdapter{requireAuth: true, onRPC: func(_ string, rpc map[string]any, send func(any)) bool {
		if rpc["method"] != "session/new" || opens.Add(1) != 2 {
			return false
		}
		// A valid authenticate result followed by a missing session id is a
		// session failure. It must not quarantine the shared host profile.
		send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "result": map[string]any{}})
		return true
	}}
	rig := newLoginSessionRig(t, fake)
	view := rig.settled(t, rig.login(t, "start", "login"))
	if view.Status != "error" || view.Code != acpAuthCodeFailed || !strings.Contains(view.Error, "会话没能重新打开") {
		t.Fatalf("unexpected reopen outcome: %s/%s", view.Status, view.Code)
	}
	assertACPInfrastructureClaims(t, rig.h, rig.key.space, false)
	rig.post(t, "account?refresh=1", "", http.StatusOK)
	if opens.Load() != 3 || fake.has("session/prompt") {
		t.Fatal("fresh account check did not reopen the session safely")
	}
}

func TestACPLoginSessionCancellationAndWriterIsolation(t *testing.T) {
	for _, dedicated := range []bool{true, false} {
		name := "shared"
		if dedicated {
			name = "dedicated"
		}
		t.Run(name, func(t *testing.T) {
			fake := &fakeACPAdapter{onRPC: func(_ string, rpc map[string]any, _ func(any)) bool { return rpc["method"] == "authenticate" }}
			rig := newLoginSessionRig(t, fake)
			live, err := rig.h.acp.ensure(context.Background(), "tenant", rig.key.agent, rig.key.sid)
			if err != nil {
				t.Fatal(err)
			}
			if dedicated {
				live.containerID = "fixture-container"
			}
			view := rig.login(t, "start", "login")
			if view.Status != "pending" || !fake.has("authenticate") {
				t.Fatalf("RPC did not start: %s/%s", view.Status, view.Code)
			}
			result := rig.settled(t, rig.login(t, "cancel", view.AttemptID))
			if result.Status != "error" || result.Code != "auth_cancelled" {
				t.Fatalf("cancelled login: %s/%s", result.Status, result.Code)
			}
			assertACPInfrastructureClaims(t, rig.h, rig.key.space, false)
			if again := rig.login(t, "cancel", view.AttemptID); again.Code != result.Code || again.Status != result.Status {
				t.Fatal("repeated cancellation changed a terminal result")
			}
		})
	}
}

func TestACPLoginReplacesFailedClose(t *testing.T) {
	for _, mode := range []string{"error", "no-reply"} {
		t.Run(mode, func(t *testing.T) { checkLoginAfterFailedClose(t, mode) })
	}
}

func checkLoginAfterFailedClose(t *testing.T, mode string) {
	var calls atomic.Int32
	fake := &fakeACPAdapter{failClose: mode == "error", dropCloseReply: mode == "no-reply", onRPC: func(_ string, rpc map[string]any, _ func(any)) bool {
		return rpc["method"] == "authenticate" && calls.Add(1) == 1
	}}
	rig := newLoginSessionRig(t, fake)
	first := rig.login(t, "start", "login")
	if first.Status != acpLoginPending {
		t.Fatalf("first login did not start: %+v", first)
	}
	second := rig.settled(t, rig.login(t, "start", "login"))
	fake.mu.Lock()
	fake.dropCloseReply = false
	fake.mu.Unlock()
	if second.Status != acpLoginSuccess || second.AttemptID == first.AttemptID || calls.Load() != 2 {
		t.Fatalf("failed close blocked new login: %+v", second)
	}
	assertACPInfrastructureClaims(t, rig.h, rig.key.space, false)
}

func TestACPLoginSessionLostProcessAndDeadline(t *testing.T) {
	for _, mode := range []string{"exit", "expired"} {
		t.Run(mode, func(t *testing.T) {
			fake := &fakeACPAdapter{}
			fake.onRPC = func(process string, rpc map[string]any, _ func(any)) bool {
				if rpc["method"] != "authenticate" {
					return false
				}
				if mode == "exit" {
					fake.exit(process)
				}
				return true
			}
			rig := newLoginSessionRig(t, fake)
			ctx := httpx.WithPrincipal(context.Background(), rig.actor)
			live, err := rig.h.acp.ensure(ctx, "tenant", rig.key.agent, rig.key.sid)
			if err != nil {
				t.Fatal(err)
			}
			live.containerID = "fixture-container"
			ctx, cancel := context.WithTimeout(ctx, time.Second)
			defer cancel()
			view := rig.h.runACPLogin(ctx, rig.key, &acpLoginSession{method: "login"})
			if !fake.has("authenticate") || view.Status != "unknown" || view.Code == "auth_outcome_unknown" {
				t.Fatalf("lost attempt with confirmed shutdown: %s/%s", view.Status, view.Code)
			}
			if mode == "expired" && view.Code != "auth_timeout" {
				t.Fatal("missing deadline reason")
			}
			assertACPInfrastructureClaims(t, rig.h, rig.key.space, false)
		})
	}
}

func TestACPLoginAccountRefreshReadsNewProcessWithoutSecrets(t *testing.T) {
	var initializations atomic.Int32
	fake := &fakeACPAdapter{onRPC: func(_ string, rpc map[string]any, send func(any)) bool {
		if rpc["method"] != "initialize" {
			return false
		}
		send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "result": map[string]any{
			"_meta": map[string]any{"account": map[string]any{"signedIn": initializations.Add(1) > 1, "email": "private-example"}},
			"authMethods": []any{
				map[string]any{"id": "interactive", "type": "agent"},
				map[string]any{"id": "tty", "type": "terminal", "name": "Login", "env": map[string]any{"EXAMPLE": "private-example"}},
				"private-example", // malformed adapter entries must also be dropped
			},
		}})
		return true
	}}
	rig := newLoginSessionRig(t, fake)
	for i, path := range []string{"account", "account", "account?refresh=1"} {
		w := rig.post(t, path, "", 200)
		var result struct {
			SignedIn *bool `json:"signedIn"`
		}
		if json.Unmarshal(w.Body.Bytes(), &result) != nil || result.SignedIn == nil || *result.SignedIn != (i == 2) {
			t.Fatalf("wrong live account at check %d", i)
		}
		if strings.Contains(w.Body.String(), "private-example") || strings.Contains(w.Body.String(), `"type":"terminal"`) || !strings.Contains(w.Body.String(), `"type":"agent"`) {
			t.Fatal("account response leaked metadata or lost a login option")
		}
	}
	if initializations.Load() != 2 || fake.has("authenticate") || fake.has("session/prompt") {
		t.Fatal("account check repeated a login or did not refresh initialize")
	}
}

func TestCodexDeviceMissingAndLateCancelAreTerminal(t *testing.T) {
	rig := newDeviceTestRig(t)
	attempt := rig.start(t)
	router := chi.NewRouter()
	router.Post("/{spaceId}/{profileId}/poll", rig.h.codexDevicePoll)
	router.Post("/{spaceId}/{profileId}/cancel", rig.h.codexDeviceCancel)
	request := func(user, id, action string) acpDevicePublic {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"attemptId": id})
		r := httptest.NewRequest("POST", "/"+rig.space.ID+"/codex/"+action, strings.NewReader(string(body)))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r.WithContext(httpx.WithPrincipal(r.Context(), httpx.Principal{TenantID: "tenant", UserID: user, Role: "owner"})))
		var response struct {
			Cancelled bool            `json:"cancelled"`
			Device    acpDevicePublic `json:"device"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil || response.Cancelled || response.Device.AttemptID != id || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("unexpected %s response: status=%d", action, w.Code)
		}
		return response.Device
	}
	for _, action := range []string{"poll", "cancel"} {
		for _, view := range []acpDevicePublic{request("other", attempt.AttemptID, action), request("user", "missing", action)} {
			if view.Status != "unknown" || view.Code != "" || view.UserCode != "" || view.VerificationURI != "" {
				t.Fatal("missing or foreign login exposed a device challenge or implied a write")
			}
		}
	}
	rig.advance(6 * time.Second)
	if view := request("user", attempt.AttemptID, "poll"); view.Status != "success" {
		t.Fatal("owner could not complete login")
	}
	if view := request("user", attempt.AttemptID, "cancel"); view.Status != "success" || rig.writes.Load() != 1 {
		t.Fatal("late cancellation obscured or repeated the credential write")
	}
}

func TestACPLoginAccountSignalsAndURLSafety(t *testing.T) {
	if acpInitialAccount("codex", map[string]any{"authMethods": []any{}}) != nil {
		t.Fatal("empty method list is not proof of a login")
	}
	for _, method := range []any{nil, "grok.com", "cached_token"} {
		got := acpInitialAccount("grok", map[string]any{"_meta": map[string]any{"defaultAuthMethodId": method}})
		if got == nil || *got != (method == "cached_token") {
			t.Fatalf("wrong Grok account signal for %v", method)
		}
	}
	live := &acpLiveRuntime{state: map[string]any{"state": "idle", "authenticated": false}}
	if live.accountSignedIn() != nil {
		t.Fatal("idle runtime without an explicit login signal was treated as signed in or out")
	}
	live.state["authenticated"], live.state["authRequired"] = true, true
	if got := live.accountSignedIn(); got == nil || *got {
		t.Fatal("fresh auth_required must override previous authentication")
	}
	valid := "https://accounts.x.ai/oauth2/device?user_code=EXAMPLE"
	if link, code, ok := grokLoginURL(valid); !ok || link != valid || code != "EXAMPLE" {
		t.Fatal("valid device link rejected")
	}
	for _, raw := range []string{"javascript:bad", "http://grok.com/", "https://grok.com.evil.test/", "https://name@grok.com/", "https://grok.com:8443/"} {
		if _, _, ok := grokLoginURL(raw); ok {
			t.Fatal("accepted unsafe URL")
		}
	}
}
