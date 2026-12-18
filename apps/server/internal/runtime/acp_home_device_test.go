// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestACPDeviceSwitchClearsManagedKeyThenPreservesOAuthOnRestart(t *testing.T) {
	rig := newDeviceTestRig(t)
	home := "/workspace/.zakura/acp/codex/home"
	scope, _ := json.Marshal([]string{"tenant", rig.space.ID, "codex"})
	fs := acpManagedFS{call: rig.fs.call, space: rig.space.ID, home: home, scope: string(scope), secret: rig.h.deps.Secret}
	setup := acpSetup{ID: "codex", SetupMode: "api_key", ModelProvider: "native", Managed: map[string]string{"api_key": "old-key", "base_url": "https://example.invalid", "model": "fixture"}}
	files, _ := acpRuntimeFiles(home, setup, nil, "")
	if err := fs.reconcile(context.Background(), setup, files); err != nil {
		t.Fatal(err)
	}
	root := strings.TrimPrefix(home, "/workspace")
	rig.fs.put(root+"/sentinel.pem", "user-certificate")
	a := rig.start(t)
	rig.advance(6 * time.Second)
	a, err := rig.h.pollACPDeviceAttempt(context.Background(), "user", "tenant", rig.space.ID, "codex", a.AttemptID)
	if err != nil || a.Status != "complete" {
		t.Fatalf("device mode switch: %+v %v", a, err)
	}
	if _, exists := rig.fs.files[root+"/.codex/config.toml"]; exists {
		t.Fatal("managed provider config survived device login")
	}
	oauth := rig.fs.files[root+"/.codex/auth.json"]
	if !strings.Contains(oauth, "access-secret") || rig.fs.files[root+"/sentinel.pem"] != "user-certificate" {
		t.Fatal("OAuth not saved or sentinel lost")
	}
	target, err := rig.h.codexDeviceTarget(context.Background(), "tenant", rig.space.ID, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rig.h.prepareACPFiles(context.Background(), target.runner, target.exec, "codex", target.setup, ""); err != nil {
		t.Fatalf("saved OAuth cannot start: %v", err)
	}
	if rig.fs.files[root+"/.codex/auth.json"] != oauth {
		t.Fatal("restart changed OAuth credentials")
	}
}

func TestACPDeviceDoesNotOverwriteExistingUnownedOAuth(t *testing.T) {
	rig := newDeviceTestRig(t)
	root := "/.zakura/acp/codex/home"
	oauth := `{"auth_mode":"chatgpt","tokens":{"access_token":"existing-user-oauth"}}`
	rig.fs.put(root+"/.codex/auth.json", oauth)
	a := rig.start(t)
	rig.advance(6 * time.Second)
	a, err := rig.h.pollACPDeviceAttempt(context.Background(), "user", "tenant", rig.space.ID, "codex", a.AttemptID)
	if err != nil || a.Status != "unknown" {
		t.Fatalf("expected safe conflict: %+v %v", a, err)
	}
	if rig.writes.Load() != 0 || rig.fs.files[root+"/.codex/auth.json"] != oauth {
		t.Fatal("existing OAuth replaced")
	}
	stored, err := rig.h.acpDeviceLoad(context.Background(), "user", "tenant", rig.space.ID, "codex", a.AttemptID)
	if err != nil || stored.Status != "unknown" || !strings.Contains(stored.Error, "conflict") || strings.Contains(stored.Error, "existing-user-oauth") {
		t.Fatalf("unsafe conflict status: %+v %v", stored.public(), err)
	}
}

func TestACPDeviceReauthReplacesOwnedOAuthAndSettlesCompletedPendingAttempt(t *testing.T) {
	rig := newDeviceTestRig(t)
	ctx := context.Background()
	root := "/.zakura/acp/codex/home"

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
	if err != nil || first.Status != "complete" {
		t.Fatalf("initial device login failed: %+v %v", first, err)
	}
	cur, err = rig.h.currentACPDeviceAttempt(ctx, "user", "tenant", rig.space.ID, "codex")
	if err != nil || cur != nil {
		t.Fatalf("completed attempt should not remain active: %+v %v", cur, err)
	}

	// Simulate codex-acp refreshing tokens in place during normal usage.
	rig.fs.put(root+"/.codex/auth.json", `{"auth_mode":"chatgpt","OPENAI_API_KEY":null,"tokens":{"access_token":"refreshed-by-codex","refresh_token":"refresh-2"},"last_refresh":"2026-12-18T00:00:00Z"}`)

	// 2. Second Codex device login starts, user authorizes on OpenAI, and navigates directly to Chat
	// (calling acquireACPTransientAuthLock without waiting for Settings sheet polling).
	second := rig.start(t)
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
		t.Fatalf("expected second device attempt to succeed, got %+v %v", stored, err)
	}
	if !strings.Contains(rig.fs.files[root+"/.codex/auth.json"], "access-secret") {
		t.Fatalf("expected auth.json to be updated by re-auth, got %s", rig.fs.files[root+"/.codex/auth.json"])
	}
}
