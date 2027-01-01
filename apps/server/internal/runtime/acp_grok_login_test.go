// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

func TestACPGrokDeviceExchange(t *testing.T) {
	if acpLoginTTLFor("grok.com") != 30*time.Minute || acpLoginURLWait != 20*time.Second || acpLoginTTLFor("login") != acpLoginLifetime {
		t.Fatal("unexpected sign-in deadlines")
	}
	for _, outcome := range []string{"confirmed", "cancelled", "expired", "rejected", "external", "not-device", "unsafe-link"} {
		t.Run(outcome, func(t *testing.T) {
			fake := &fakeACPAdapter{}
			var authID any // only touched by the single fake-adapter dispatch loop
			var calls, polls atomic.Int32
			confirm := make(chan struct{})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			fake.onRPC = func(_ string, rpc map[string]any, send func(any)) bool {
				method := rpc["method"]
				if method != "authenticate" && method != "_x.ai/auth/get_url" {
					return false
				}
				if rpc["params"].(map[string]any)["methodId"] != "grok.com" {
					t.Error("wrong device method")
				}
				if method == "authenticate" {
					calls.Add(1)
					authID = rpc["id"]
					if outcome == "rejected" {
						send(map[string]any{"jsonrpc": "2.0", "id": authID, "error": map[string]any{"code": -32603, "message": "Internal error", "data": map[string]any{"message": "account rejected"}}})
					}
					return true // do not answer until the user confirms
				}
				n := polls.Add(1)
				if outcome == "expired" {
					return true // the URL RPC itself may hang
				}
				result := map[string]any{"auth_url": nil}
				if authID != nil && n >= 2 {
					result["auth_url"] = "https://accounts.x.ai/oauth2/device?user_code=TEST-CODE"
					result["mode"], result["external_provider"] = "device", outcome == "external"
					if outcome == "not-device" {
						result["mode"] = "browser"
					}
					if outcome == "unsafe-link" {
						result["auth_url"] = "https://accounts.x.ai@other.invalid/device?user_code=TEST-CODE"
					}
				}
				send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "result": result})
				if outcome == "confirmed" && result["auth_url"] != nil {
					select {
					case <-ctx.Done():
					case <-confirm:
						send(map[string]any{"jsonrpc": "2.0", "id": authID, "result": map[string]any{}})
					}
				}
				return true
			}
			m, agent, session := acpAuthHarness(t, fake)
			live, err := m.ensure(ctx, "tenant", agent.ID, session.ID)
			if err != nil {
				t.Fatal(err)
			}
			attemptCtx, stop := context.WithCancel(ctx)
			if outcome == "expired" {
				stop()
				attemptCtx, stop = context.WithTimeout(ctx, 250*time.Millisecond)
			}
			defer stop()
			key := acpLoginScope{tenant: "tenant", space: agent.SpaceID, agent: agent.ID, sid: session.ID, user: "user"}
			s := &acpLoginSession{method: grokAccountMethod, urlReady: make(chan struct{}), cancel: stop, view: acpDevicePublic{Status: acpLoginPending, AttemptID: "a"}}
			m.h.logins.items = map[acpLoginScope]*acpLoginSession{key: s}
			done := make(chan acpDevicePublic, 1)
			go func() {
				done <- m.h.grokDeviceExchange(attemptCtx, s, live, func(context.Context) error { return nil })
			}()
			if outcome == "confirmed" || outcome == "cancelled" {
				select {
				case <-s.urlReady:
				case <-ctx.Done():
					t.Fatal("blocked authenticate prevented URL discovery")
				}
				if v := m.h.logins.lookup(key, "a", false); v.UserCode != "TEST-CODE" || v.Status != acpLoginPending || polls.Load() < 2 {
					t.Fatal("delayed device URL not delivered")
				}
				for _, other := range []acpLoginScope{
					{tenant: key.tenant, space: key.space, agent: key.agent, sid: key.sid, user: "other"},
					{tenant: key.tenant, space: key.space, agent: key.agent, sid: "other", user: key.user},
				} {
					if v := m.h.logins.lookup(other, "a", true); v.VerificationURI != "" || v.UserCode != "" || attemptCtx.Err() != nil {
						t.Fatal("device attempt disclosed or cancelled outside its scope")
					}
				}
				if raw, _ := json.Marshal(live.snapshot()); strings.Contains(string(raw), "TEST-CODE") {
					t.Fatal("device code leaked to snapshot")
				}
				if outcome == "confirmed" {
					close(confirm)
				} else {
					m.h.logins.lookup(key, "a", true)
				}
			}
			select {
			case got := <-done:
				want := acpLoginError
				if outcome == "confirmed" {
					want = acpLoginSuccess
				}
				if calls.Load() != 1 || got.Status != want || got.UserCode != "" || got.VerificationURI != "" || strings.Contains(got.Error, "TEST-CODE") {
					t.Fatalf("authenticate calls=%d status=%q code=%q", calls.Load(), got.Status, got.Code)
				}
				if outcome == "expired" && got.Code != acpAuthCodeTimeout || outcome == "cancelled" && got.Code != "auth_cancelled" || outcome == "rejected" && !strings.Contains(got.Error, "account rejected") {
					t.Errorf("unexpected outcome %s: %s", got.Code, got.Error)
				}
			case <-ctx.Done():
				t.Fatal("login worker did not stop")
			}
		})
	}
}

// Run the compatibility route through the actual registry, supervisor, runner
// transport and SQL leases. Only the adapter and the container stop are fake.
func TestACPGrokLoginWriterLifetime(t *testing.T) {
	for _, outcome := range []string{"cached", "cancel", "unconfirmed"} {
		t.Run(outcome, func(t *testing.T) {
			fake := &fakeACPAdapter{failClose: outcome == "unconfirmed"}
			var authenticated bool // accessed only on the fake runner dispatch loop
			fake.onRPC = func(_ string, rpc map[string]any, send func(any)) bool {
				var result map[string]any
				switch rpc["method"] {
				case "initialize":
					result = map[string]any{"authMethods": []any{map[string]any{"id": grokAccountMethod}}}
				case "authenticate":
					authenticated = true
					if outcome != "cached" {
						return true
					}
					result = map[string]any{} // cached credentials: no URL required
				case "_x.ai/auth/get_url":
					if outcome == "cached" {
						return true // successful authenticate must interrupt a stuck probe
					}
					result = map[string]any{}
					if authenticated {
						result = map[string]any{"mode": "device", "auth_url": "https://accounts.x.ai/device?user_code=TEST-ONLY"}
					}
				default:
					return false
				}
				send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "result": result})
				return true
			}
			m, agent, _ := acpAuthHarness(t, fake)
			h := m.h
			h.acp = m
			actor := httpx.Principal{TenantID: "tenant", UserID: "user", Role: "owner"}
			ctx, cancel := context.WithTimeout(httpx.WithPrincipal(context.Background(), actor), 8*time.Second)
			defer cancel()
			if err := h.saveSpaceACP(ctx, "tenant", agent.SpaceID, map[string]any{"agents": map[string]any{"grok": map[string]any{
				"enabled": true, "setupMode": "oauth", "modelProvider": "native",
			}}}); err != nil {
				t.Fatal(err)
			}
			sess, err := h.store.CreateSession(ctx, "tenant", "", agent.ID, Session{Kind: "acp", Origin: json.RawMessage(`{"acpProfileId":"grok"}`)})
			if err != nil {
				t.Fatal(err)
			}
			profile, err := h.acpProfile(ctx, "tenant", agent.ID, "grok")
			if err != nil {
				t.Fatal(err)
			}
			// The fixture speaks ACP over a PTY. Publish it as a dedicated
			// container with the native profile's real launch fingerprint.
			image := profile["image"].(string)
			delete(profile, "image")
			live, err := m.start(ctx, "tenant", agent.ID, sess.ID, "grok", "", sess, profile)
			if err != nil {
				t.Fatal(err)
			}
			profile["image"] = image
			live.containerID, live.adapterImage = "fake-grok-container", image
			live.launchFingerprint = acpProfileFingerprint(profile)
			m.mu.Lock()
			m.runtimes["tenant\x00"+sess.ID] = live
			m.mu.Unlock()
			claims := func(want int) {
				t.Helper()
				var writers, leases int
				err := h.deps.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM acp_profile_auth_locks WHERE space_id=? AND profile_id='grok' AND kind='login'), (SELECT COUNT(*) FROM computer_workspace_shared_leases WHERE space_id=?)`, agent.SpaceID, agent.SpaceID).Scan(&writers, &leases)
				if err != nil || writers != want || leases != want {
					t.Fatalf("profile writers=%d infrastructure leases=%d want=%d: %v", writers, leases, want, err)
				}
			}
			w := httptest.NewRecorder()
			h.acpAuthenticate(w, acpInfrastructureRequest(actor, agent.ID, sess.ID, `{"methodId":"grok.com"}`))
			var view acpDevicePublic
			if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(w.Body.Bytes(), &view) != nil || view.AttemptID == "" {
				t.Fatalf("expected a private login attempt; HTTP %d", w.Code)
			}
			key := acpLoginScope{tenant: "tenant", user: "user", space: agent.SpaceID, agent: agent.ID, sid: sess.ID}
			h.logins.Lock()
			attempt := h.logins.items[key]
			h.logins.Unlock()
			if attempt == nil {
				t.Fatal("legacy endpoint did not use the shared login registry")
			}
			defer attempt.cancel()
			if outcome != "cached" {
				select {
				case <-attempt.urlReady:
				case <-attempt.done:
					t.Fatalf("stopped before offering a device URL: %s", h.logins.lookup(key, view.AttemptID, false).Code)
				case <-ctx.Done():
					t.Fatal("no device URL")
				}
				claims(1)
				if v := h.logins.lookup(key, view.AttemptID, true); v.UserCode != "" || v.VerificationURI != "" {
					t.Fatal("cancel did not revoke the device challenge")
				}
			}
			select {
			case <-attempt.done:
			case <-ctx.Done():
				t.Fatal("login worker did not settle")
			}
			final := h.logins.lookup(key, view.AttemptID, false)
			if !fake.has("authenticate") || !live.isClosed() || final.VerificationURI != "" || final.UserCode != "" {
				t.Fatal("attempt did not retire the authenticated process and discard its challenge")
			}
			if outcome == "unconfirmed" {
				if final.Code != "auth_cancelled" || final.Status != acpLoginError {
					t.Fatalf("unconfirmed shutdown changed cancellation: %+v", final)
				}
				claims(0)
				return
			}
			if outcome == "cached" && final.Status != acpLoginSuccess || outcome == "cancel" && (final.Status != acpLoginError || final.Code != "auth_cancelled") {
				t.Fatalf("unexpected final result: %s/%s", final.Status, final.Code)
			}
			claims(0)
		})
	}
}

func TestACPGrokLoginRequiresNativeAccount(t *testing.T) {
	for _, tc := range []struct {
		mode, provider, command string
		want                    bool
	}{
		{"oauth", "native", "", true}, {"self", "native", "", true}, {"api_key", "native", "", false},
		{"oauth", "zakura", "", false}, {"self", "native", "custom", true},
	} {
		setup := acpSetup{ID: "grok", SetupMode: tc.mode, ModelProvider: tc.provider, Command: tc.command}
		if nativeGrokAccount(map[string]any{"setup": setup}) != tc.want || nativeGrokAccount(map[string]any{"setup": setup, "env": map[string]string{"XAI_API_KEY": "explicit"}}) {
			t.Errorf("incorrect account detection: %+v", tc)
		}
	}
}
