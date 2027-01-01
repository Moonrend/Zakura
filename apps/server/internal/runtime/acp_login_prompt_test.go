// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestACPLoginURLElicitationBeforeSession(t *testing.T) {
	const uri = "https://accounts.example.test/authorize?challenge=only-in-login"
	var authID any
	fake := &fakeACPAdapter{requireAuth: true}
	fake.onRPC = func(_ string, rpc map[string]any, send func(any)) bool {
		switch rpc["method"] {
		case "initialize":
			send(acpInitializeReply(rpc, map[string]any{"authMethods": []any{map[string]any{"id": "other-sso", "name": "Example SSO"}}}))
		case "authenticate":
			authID = rpc["id"]
			send(map[string]any{"jsonrpc": "2.0", "id": "approval", "method": "elicitation/create", "params": map[string]any{"requestId": authID, "mode": "url", "url": uri, "message": "Sign in", "elicitationId": "first"}})
		case nil:
			if rpc["id"] != "approval" {
				return false
			}
			result, _ := rpc["result"].(map[string]any)
			if result["action"] != "accept" {
				t.Errorf("unexpected response to URL elicitation: %v", result)
			}
			fake.authenticated = true
			send(map[string]any{"jsonrpc": "2.0", "id": authID, "result": map[string]any{}})
		default:
			return false
		}
		return true
	}
	rig := newLoginSessionRig(t, fake)
	v := rig.login(t, "start", "other-sso")
	if v.Status != "pending" || v.ChallengeID == "" || v.VerificationURI != uri {
		t.Fatal("missing scoped URL challenge", v.Status, v.Code)
	}
	key := rig.key
	snapshot, err := rig.h.acp.snapshot(context.Background(), key.tenant, key.agent, key.sid)
	raw, _ := json.Marshal(snapshot)
	if err != nil || strings.Contains(string(raw), "only-in-login") {
		t.Fatal("private URL leaked to runtime state", err)
	}
	accept, _ := json.Marshal(map[string]string{"attemptId": v.AttemptID, "challengeId": v.ChallengeID})
	foreign := *rig
	foreign.actor.UserID = "foreign"
	foreign.post(t, "login/open", string(accept), http.StatusConflict)
	rig.post(t, "login/open", strings.Replace(string(accept), v.ChallengeID, "stale", 1), http.StatusConflict)
	rig.post(t, "login/open", string(accept), http.StatusNoContent)
	rig.post(t, "login/open", string(accept), http.StatusConflict)
	if done := rig.settled(t, v); done.Status != "success" || done.ChallengeID != "" || done.VerificationURI != "" {
		t.Fatal("consent did not complete standard authenticate", done.Status, done.Code)
	}
}

func TestACPLoginBrowserURL(t *testing.T) {
	for _, raw := range []string{"https://user@id.example.org/", "http://id.example.org/", "https://localhost/", "https://127.0.0.1/", "https://[::1]/", "https://id.example.org:9999/", "https://id.example.org/\\test", "javascript:alert(1)"} {
		if acpBrowserURL(raw) {
			t.Errorf("unsafe browser URL %q", raw)
		}
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	reg := acpLoginRegistry{}
	s := &acpLoginSession{urlReady: make(chan struct{}), revoked: ctx.Done(), view: acpDevicePublic{Status: acpLoginPending}}
	if reg.offerLoginLink(ctx, s, "https://id.example.org/", "", "", nil) || s.view.VerificationURI != "" {
		t.Fatal("late browser handoff after cancellation")
	}
	s.view.VerificationURI, s.view.UserCode, s.view.ChallengeID = "https://id.example.org/", "A", "consent"
	if view := s.public(); view.ChallengeID != "" || view.VerificationURI != "" || view.UserCode != "" {
		t.Fatal("replaced login still allowed consent during shutdown")
	}
}

func TestACPLoginStderrScopedToAuthenticate(t *testing.T) {
	s := &acpLoginSession{urlReady: make(chan struct{}), view: acpDevicePublic{Status: acpLoginPending}}
	rt := &acpLiveRuntime{manager: &acpRuntimeManager{h: &handler{}}}
	rt.handleACPStderr([]byte("Visit https://example.test/unrelated\n"))
	rt.loginPrompt = &acpLoginPrompt{session: s, ctx: context.Background()}
	rt.handleACPStderr([]byte("docs: https://docs.example.test/\nOpen https://id.example.test/auth?challenge=priv"))
	if s.view.VerificationURI != "" {
		t.Fatal("published documentation or an incomplete URL")
	}
	rt.handleACPStderr([]byte("ate\n"))
	if s.view.VerificationURI != "https://id.example.test/auth?challenge=private" || strings.Contains(rt.stderr.summary(), "id.example.test") {
		t.Fatal("login output was lost or retained for diagnostics")
	}
}

func TestACPLoginStatusAfterAuthenticate(t *testing.T) {
	for _, state := range []string{"authenticated", "unauthenticated", "not_required"} {
		t.Run(state, func(t *testing.T) {
			fake := &fakeACPAdapter{requireAuth: true}
			fake.onRPC = func(_ string, rpc map[string]any, send func(any)) bool {
				switch rpc["method"] {
				case "session/new":
					if !fake.authenticated || state == "unauthenticated" {
						t.Error("session/new issued before sign-in")
					}
					return false
				case "initialize":
					send(acpInitializeReply(rpc, map[string]any{"authMethods": []any{map[string]any{"id": "login"}}, "agentCapabilities": map[string]any{"auth": map[string]any{"status": map[string]any{}}}}))
				case "auth/status":
					current := "unauthenticated"
					if fake.authenticated {
						current = state
					}
					send(acpInitializeReply(rpc, map[string]any{"state": current}))
				default:
					return false
				}
				return true
			}
			rig := newLoginSessionRig(t, fake)
			result := rig.settled(t, rig.login(t, "start", "login"))
			if (result.Status == acpLoginSuccess) != (state != "unauthenticated") {
				t.Fatalf("unexpected result %s/%s", result.Status, result.Code)
			}
			if !strings.Contains(rig.post(t, "account", "", 200).Body.String(), `"state":"`+state+`"`) {
				t.Fatal("stale auth status after authenticate")
			}
		})
	}
}

func TestACPLoginStatusNotificationSurvivesRefresh(t *testing.T) {
	for _, when := range []string{"during login", "during refresh"} {
		t.Run(when, func(t *testing.T) {
			fake := &fakeACPAdapter{requireAuth: true}
			fake.onRPC = func(_ string, rpc map[string]any, send func(any)) bool {
				notify := func() {
					send(map[string]any{"jsonrpc": "2.0", "method": "auth/status_update", "params": map[string]any{"state": "unauthenticated"}})
				}
				switch rpc["method"] {
				case "initialize":
					send(acpInitializeReply(rpc, map[string]any{"authMethods": []any{map[string]any{"id": "login"}}, "agentCapabilities": map[string]any{"auth": map[string]any{"status": map[string]any{}}}}))
				case "authenticate":
					if when == "during login" {
						notify()
					}
					return false
				case "auth/status":
					if !fake.authenticated {
						send(acpInitializeReply(rpc, map[string]any{"state": "unauthenticated"}))
					} else if when == "during login" {
						send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "error": map[string]any{"code": -32603, "message": "unavailable"}})
					} else {
						notify()
						send(acpInitializeReply(rpc, map[string]any{"state": "authenticated"}))
					}
				default:
					return false
				}
				return true
			}
			rig := newLoginSessionRig(t, fake)
			result := rig.settled(t, rig.login(t, "start", "login"))
			if result.Status != acpLoginError || result.Code != acpAuthCodeFailed || fake.has("session/new") {
				t.Fatalf("lost status notification: %s/%s", result.Status, result.Code)
			}
		})
	}
}

func TestACPLoginCustomDeviceExtension(t *testing.T) {
	fake := &fakeACPAdapter{requireAuth: true, onRPC: func(_ string, rpc map[string]any, send func(any)) bool {
		switch rpc["method"] {
		case "initialize":
			send(acpInitializeReply(rpc, map[string]any{"authMethods": []any{map[string]any{"id": grokAccountMethod}}}))
		case "authenticate":
			return true
		case "_x.ai/auth/get_url":
			send(acpInitializeReply(rpc, map[string]any{"mode": "device", "auth_url": "https://accounts.x.ai/device?user_code=EXAMPLE"}))
		default:
			return false
		}
		return true
	}}
	rig := newLoginSessionRig(t, fake)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := rig.h.saveSpaceACP(ctx, "tenant", rig.key.space, map[string]any{"agents": map[string]any{"local-tool": map[string]any{"enabled": true, "command": "my-launcher", "setupMode": "self"}}}); err != nil {
		t.Fatal(err)
	}
	sess, err := rig.h.store.CreateSession(ctx, "tenant", "", rig.key.agent, Session{Kind: "acp", Origin: json.RawMessage(`{"acpProfileId":"local-tool"}`)})
	if err != nil {
		t.Fatal(err)
	}
	rig.base = strings.Replace(rig.base, rig.key.sid, sess.ID, 1)
	rig.key.sid = sess.ID
	v := rig.login(t, "start", grokAccountMethod)
	if v.Status != acpLoginPending || v.UserCode != "EXAMPLE" {
		t.Fatal("device extension rejected a command-only profile", v.Status, v.Code)
	}
	if final := rig.settled(t, rig.login(t, "cancel", v.AttemptID)); final.Code != "auth_cancelled" {
		t.Fatal(final.Code)
	}
}
