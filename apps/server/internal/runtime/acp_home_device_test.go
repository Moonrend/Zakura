// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestACPDeviceOpaqueIdentity(t *testing.T) {
	r := newDeviceTestRig(t)
	client := r.h.deps.HTTPClient
	transport := client.Transport
	client.Transport = deviceRoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/oauth/token" {
			return deviceResponse(200, `{"access_token":"fixture","id_token":"opaque-provider-id"}`), nil
		}
		return transport.RoundTrip(req)
	})
	r.complete(t, r.start(t))
	b := r.home(t, "user:user", nil)
	if b.candidate || b.record.LegacyDigest != "" {
		t.Fatal("device config was rejected or fingerprinted")
	}
	if !strings.Contains(r.fs.files[strings.TrimPrefix(b.fs.home, "/workspace")+"/.codex/auth.json"], "opaque-provider-id") {
		t.Fatal("provider identity was lost")
	}
}

func (r *deviceTestRig) home(t *testing.T, actor string, change func(*acpDeviceTarget)) *acpHomeBinding {
	t.Helper()
	ctx := context.Background()
	target, err := r.h.codexDeviceTarget(ctx, "tenant", r.space.ID, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change(&target)
	}
	b, err := r.h.lookupACPHome(ctx, target.runner, target.exec, target.setup, actor, false)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
func (r *deviceTestRig) complete(t *testing.T, a acpDevicePublic) {
	t.Helper()
	r.advance(6 * time.Second)
	res, err := r.h.pollACPDeviceAttempt(context.Background(), "user", "tenant", r.space.ID, "codex", a.AttemptID)
	if err != nil || res.Status != "success" {
		t.Fatal("grant failed", res.Status, res.Error, err)
	}
	assertACPHomeReleased(t, r)
}
func TestACPHomeNativeKeyRoundTrip(t *testing.T) {
	r := newDeviceTestRig(t)
	ctx := context.Background()
	r.complete(t, r.start(t))
	target, err := r.h.codexDeviceTarget(ctx, "tenant", r.space.ID, "codex")
	if err != nil {
		t.Fatal(err)
	}
	key := func(target *acpDeviceTarget) {
		target.setup.SetupMode = "api_key"
		target.setup.Managed = map[string]string{"api_key": "fixture", "model": "fixture"}
	}
	native := r.home(t, "user:user", nil)
	credential := strings.TrimPrefix(native.fs.home, "/workspace") + "/.codex/auth.json"
	before := r.fs.files[credential]
	if err := r.h.acquireACPTransientAuthLock(ctx, "tenant", r.space.ID, "codex", "protocol", "mode-switch", time.Minute, target.exec); err != nil {
		t.Fatal(err)
	}
	b := r.home(t, "user:user", key)
	env, err := r.h.prepareACPFilesTracked(ctx, target.runner, target.exec, "codex", b.setup, "", acpManagedFS{binding: b, launch: true})
	if err != nil || env["CODEX_HOME"] == native.fs.home+"/.codex" || env["CODEX_HOME"] != b.fs.home+"/.codex" {
		t.Fatal("key projection crossed native login", err)
	}
	if err := r.h.confirmACPHome(ctx, b, "mode-switch"); err != nil {
		t.Fatal(err)
	}
	if err := r.h.releaseACPAuthLock(ctx, "tenant", r.space.ID, "codex", "mode-switch"); err != nil {
		t.Fatal(err)
	}
	if r.start(t).Status != "success" || before == "" || r.fs.files[credential] != before || r.home(t, "user:user", nil).fs.home != native.fs.home {
		t.Fatal("returning to OAuth changed the original login")
	}
	if again := r.home(t, "user:user", key); again.candidate || again.fs.home != b.fs.home {
		t.Fatal("returning to key mode lost the key projection")
	}
	assertACPHomeReleased(t, r)
}

func TestACPDeviceRevokedBeforePublication(t *testing.T) {
	r := newDeviceTestRig(t)
	ctx := context.Background()
	r.complete(t, r.start(t))
	before := r.home(t, "user:user", nil)
	a, err := r.h.startDeviceLogin(ctx, "user", "tenant", r.space.ID, "codex", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.h.deps.DB.Exec(`DELETE FROM tenant_memberships WHERE user_id='user'`); err != nil {
		t.Fatal(err)
	}
	r.advance(6 * time.Second)
	res, err := r.h.pollACPDeviceAttempt(ctx, "user", "tenant", r.space.ID, "codex", a.AttemptID)
	if err != nil || res.Status == "success" || r.home(t, "user:user", nil).fs.home != before.fs.home {
		t.Fatal("revoked attempt replaced original account", err)
	}
	assertACPHomeReleased(t, r)
}

func TestACPDeviceReuseRestartAndRollback(t *testing.T) {
	r := newDeviceTestRig(t)
	ctx := context.Background()
	r.complete(t, r.start(t))
	b := r.home(t, "user:user", nil)
	if b.candidate {
		t.Fatal("login not found")
	}
	fresh := &handler{deps: r.h.deps, store: r.h.store, hub: r.h.hub, acp: r.h.acp}
	r.h = fresh
	if r.start(t).Status != "success" || r.exchanges.Load() != 1 || r.writes.Load() != 1 {
		t.Fatal("unnecessary challenge after restart")
	}
	assertACPHomeReleased(t, r)
	force := func() acpDevicePublic {
		a, err := r.h.startDeviceLogin(ctx, "user", "tenant", r.space.ID, "codex", true)
		if err != nil || a.Status != "pending" {
			t.Fatal("reauthorization", err)
		}
		return a
	}
	for _, reason := range []string{"cancel", "lost", "timeout"} {
		a := force()
		switch reason {
		case "cancel":
			if err := r.h.cancelACPDeviceAttempt(ctx, "user", "tenant", r.space.ID, "codex", a.AttemptID); err != nil {
				t.Fatal(err)
			}
		default:
			r.failWrite.Store(reason == "lost")
			if reason == "timeout" {
				r.advance(codexDeviceTTL)
			}
			r.advance(6 * time.Second)
			res, err := r.h.pollACPDeviceAttempt(ctx, "user", "tenant", r.space.ID, "codex", a.AttemptID)
			if err != nil || res.Status == "success" {
				t.Fatal(reason, err)
			}
			r.failWrite.Store(false)
		}
		assertACPHomeReleased(t, r)
		if current := r.home(t, "user:user", nil); current.candidate || current.fs.home != b.fs.home || r.start(t).Status != "success" {
			t.Fatal("previous login lost", reason)
		}
	}
	r.complete(t, force())
	if r.home(t, "user:user", nil).fs.home == b.fs.home {
		t.Fatal("reauthentication reused old directory")
	}
}

func TestACPDeviceReauthUsesSeparateHomeAndSettlesCompletedPendingAttempt(t *testing.T) {
	rig := newDeviceTestRig(t)
	ctx := context.Background()

	// 1. Initial Codex device login succeeds and writes auth.json.
	first := rig.start(t)
	cur, err := rig.h.currentACPDeviceAttempt(ctx, "user", "tenant", rig.space.ID, "codex")
	if err != nil || cur == nil || cur.AttemptID != first.AttemptID || cur.Status != "pending" {
		t.Fatalf("expected current pending device attempt, got %+v %v", cur, err)
	}
	otherCur, err := rig.h.currentACPDeviceAttempt(ctx, "other-user", "tenant", rig.space.ID, "codex")
	if err != nil || otherCur != nil {
		t.Fatalf("cross-user current attempt leaked: %+v %v", otherCur, err)
	}
	rig.advance(6 * time.Second)
	first, err = rig.h.pollACPDeviceAttempt(ctx, "user", "tenant", rig.space.ID, "codex", first.AttemptID)
	if err != nil || first.Status != "success" {
		t.Fatalf("initial device login failed: %+v %v", first, err)
	}
	cur, err = rig.h.currentACPDeviceAttempt(ctx, "user", "tenant", rig.space.ID, "codex")
	if err != nil || cur != nil {
		t.Fatalf("completed attempt should not remain active: %+v %v", cur, err)
	}

	root := strings.TrimPrefix(rig.home(t, "user:user", nil).fs.home, "/workspace")
	// Simulate codex-acp refreshing tokens in place during normal usage.
	rig.fs.put(root+"/.codex/auth.json", `{"auth_mode":"chatgpt","OPENAI_API_KEY":null,"tokens":{"access_token":"refreshed-by-codex","refresh_token":"refresh-2"},"last_refresh":"2026-12-18T00:00:00Z"}`)

	refreshed := rig.fs.files[root+"/.codex/auth.json"]
	// 2. Second Codex device login starts, user authorizes on OpenAI, and navigates directly to Chat
	// (calling acquireACPTransientAuthLock without waiting for Settings sheet polling).
	if rig.start(t).Status != "success" {
		t.Fatal("CLI refresh forced a new device challenge")
	}
	second, err := rig.h.startDeviceLogin(ctx, "user", "tenant", rig.space.ID, "codex", true)
	if err != nil || second.Status != "pending" {
		t.Fatal("explicit reauthorization failed", err)
	}
	rig.advance(6 * time.Second)
	_, exec, err := rig.h.acpSpaceRunner(ctx, "tenant", rig.space.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := rig.h.acquireACPTransientAuthLock(ctx, "tenant", rig.space.ID, "codex", "protocol", "chat-start", time.Minute, exec); err != nil {
		t.Fatalf("expected completed pending device login to settle and release lock, got %v", err)
	}
	if err := rig.h.releaseACPAuthLock(ctx, "tenant", rig.space.ID, "codex", "chat-start"); err != nil {
		t.Fatal(err)
	}
	stored, err := rig.h.acpDeviceLoad(ctx, "user", "tenant", rig.space.ID, "codex", second.AttemptID)
	if err != nil || stored.Status != "succeeded" {
		t.Fatal("isolated sign-in did not settle")
	}
	b := rig.home(t, "user:user", nil)
	if b.candidate || b.fs.home == "/workspace"+root || rig.fs.files[root+"/.codex/auth.json"] != refreshed {
		t.Fatal("refreshed account replaced")
	}
}
