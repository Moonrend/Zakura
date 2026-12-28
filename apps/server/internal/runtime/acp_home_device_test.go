// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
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
	if err != nil || a.Status != "success" {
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
	ctx := context.Background()
	for range 2 {
		_, err := rig.h.startACPDeviceAttempt(ctx, "user", "tenant", rig.space.ID, "codex")
		if !errors.Is(err, errACPManagedConflict) || !strings.Contains(err.Error(), ".codex/auth.json") || strings.Contains(err.Error(), "existing-user-oauth") {
			t.Fatal("preflight did not safely reject repeat login")
		}
	}
	if rig.writes.Load() != 0 || rig.exchanges.Load() != 0 || rig.fs.files[root+"/.codex/auth.json"] != oauth {
		t.Fatal("existing OAuth replaced or new grant redeemed")
	}
}

func TestACPDeviceReauthUsesSeparateHomeAndSettlesCompletedPendingAttempt(t *testing.T) {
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
	if err != nil || first.Status != "success" {
		t.Fatalf("initial device login failed: %+v %v", first, err)
	}
	cur, err = rig.h.currentACPDeviceAttempt(ctx, "user", "tenant", rig.space.ID, "codex")
	if err != nil || cur != nil {
		t.Fatalf("completed attempt should not remain active: %+v %v", cur, err)
	}

	// Simulate codex-acp refreshing tokens in place during normal usage.
	rig.fs.put(root+"/.codex/auth.json", `{"auth_mode":"chatgpt","OPENAI_API_KEY":null,"tokens":{"access_token":"refreshed-by-codex","refresh_token":"refresh-2"},"last_refresh":"2026-12-18T00:00:00Z"}`)

	refreshed := rig.fs.files[root+"/.codex/auth.json"]
	if _, err := rig.h.startACPDeviceAttempt(ctx, "user", "tenant", rig.space.ID, "codex"); !errors.Is(err, errACPManagedConflict) {
		t.Fatal("a prior success must not permit overwriting refreshed tokens")
	}
	selectHome := func(slot string) {
		t.Helper()
		if err := rig.h.saveSpaceACP(ctx, "tenant", rig.space.ID, map[string]any{"agents": map[string]any{"codex": map[string]any{"enabled": true, "setupMode": "oauth", "modelProvider": "native", "managed": map[string]string{"home_native": slot}}}}); err != nil {
			t.Fatal(err)
		}
	}
	selectHome("1")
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
		t.Fatal("isolated sign-in did not settle")
	}
	if !strings.Contains(rig.fs.files[root+"_native-1/.codex/auth.json"], "access-secret") {
		t.Fatal("new login missing")
	}
	selectHome("")
	target, err := rig.h.codexDeviceTarget(ctx, "tenant", rig.space.ID, "codex")
	if err != nil {
		t.Fatal(err)
	}
	env, err := rig.h.prepareACPFilesTracked(ctx, target.runner, target.exec, "codex", target.setup, "", acpManagedFS{launch: true})
	if err != nil || env["CODEX_HOME"] != "/workspace"+root+"/.codex" || rig.fs.files[root+"/.codex/auth.json"] != refreshed {
		t.Fatal("original login no longer selectable", err)
	}
}
