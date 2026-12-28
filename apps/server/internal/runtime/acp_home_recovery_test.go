// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

func TestACPHomeCLIRefresh(t *testing.T) {
	for _, id := range []string{"codex", "grok"} {
		t.Run(id, func(t *testing.T) {
			fixture := newACPHomeFixture()
			fs := acpHomeTestFS(fixture, id)
			setup := acpSetup{ID: id, SetupMode: "oauth", ModelProvider: "native"}
			name := "." + id + "/config.toml"
			file := acpRuntimeFile{Path: fs.home + "/" + name, Content: "\n"}
			path := strings.TrimPrefix(file.Path, "/workspace")
			fs.launch = true
			if err := fs.reconcile(context.Background(), setup, []acpRuntimeFile{file}); err != nil {
				t.Fatal(err)
			}
			edit := "# api_key is unset\n[projects.\"fixture\"]\ntrust_level = \"trusted\"\n"
			if id == "grok" {
				edit = "[marketplace]\ndefault_skills_installs_purged = true\n"
			}
			fixture.put(path, edit)
			for _, launch := range []bool{false, true, true} {
				fs.launch = launch
				var files []acpRuntimeFile
				if launch {
					files = []acpRuntimeFile{file}
				}
				if err := fs.reconcile(context.Background(), setup, files); err != nil {
					t.Errorf("launch=%t: %v", launch, err)
				}
				if fixture.files[path] != edit {
					t.Fatal("CLI edit overwritten")
				}
			}
		})
	}
}

func TestACPHomeLegacyConflictReleasesDevice(t *testing.T) {
	r := newDeviceTestRig(t)
	ctx := context.Background()
	const path = "/.zakura/acp/codex/home/.codex/config.toml"
	a := r.start(t)
	r.fs.put(path, `model_provider = "private-fixture"`)
	r.advance(6 * time.Second)
	a, err := r.h.pollACPDeviceAttempt(ctx, "user", "tenant", r.space.ID, "codex", a.AttemptID)
	if err != nil || a.Status != "error" || !strings.Contains(a.Error, ".codex/config.toml") || strings.Contains(a.Error, "private-fixture") || r.writes.Load() != 0 {
		t.Errorf("unexpected conflict status %s %v", a.Status, err)
	}
	_, err = r.h.startACPDeviceAttempt(ctx, "user", "tenant", r.space.ID, "codex")
	if !errors.Is(err, errACPManagedConflict) {
		t.Fatal("known conflict stranded the device lock")
	}
	assertACPHomeReleased(t, r)
}

func TestACPHomeRecoverySeparation(t *testing.T) {
	r := newDeviceTestRig(t)
	ctx := context.Background()
	target, err := r.h.codexDeviceTarget(ctx, "tenant", r.space.ID, "codex")
	if err != nil {
		t.Fatal(err)
	}
	setup := target.setup
	setup.SetupMode = "api_key"
	setup.Managed = map[string]string{"api_key": "test-only", "home_api": "1"}
	prepare := func() (map[string]string, error) {
		return r.h.prepareACPFilesTracked(ctx, target.runner, target.exec, setup.ID, setup, "", acpManagedFS{launch: true})
	}
	original := "/.zakura/acp/codex/home/.codex/auth.json"
	r.fs.put(original, `{"tokens":{"access_token":"fixture"}}`)
	env, err := prepare()
	if err != nil || env["CODEX_HOME"] != "/workspace/.zakura/acp/codex/home_api-1/.codex" {
		t.Fatal("wrong isolated key home", err)
	}
	first := acpProfileFingerprint(map[string]any{"setup": setup})
	src := "/.zakura/acp/codex/home_api-1/" + acpManagedManifest
	setup.Managed["home_api"] = "2"
	if first == acpProfileFingerprint(map[string]any{"setup": setup}) {
		t.Fatal("stale launch fingerprint")
	}
	r.fs.put("/.zakura/acp/codex/home_api-2/"+acpManagedManifest, r.fs.files[src])
	if _, err = prepare(); !errors.Is(err, errACPManagedConflict) || !strings.Contains(err.Error(), acpManagedManifest) {
		t.Fatal("receipt accepted across slots")
	}
	setup.ID = "grok"
	r.fs.put("/.zakura/acp/grok/home_api-2/"+acpManagedManifest, r.fs.files[src])
	if _, err = prepare(); !errors.Is(err, errACPManagedConflict) {
		t.Fatal("receipt accepted across profiles")
	}
	setup.Managed["home_api"] = "../home"
	if _, err = prepare(); err == nil {
		t.Fatal("path injected into slot")
	}
	setup = target.setup
	env, err = prepare()
	if err != nil || env["CODEX_HOME"] != "/workspace/.zakura/acp/codex/home/.codex" || r.fs.files[original] != `{"tokens":{"access_token":"fixture"}}` {
		t.Fatal("native account not preserved")
	}
}

func TestACPHomeReadFailureIsNotOwnership(t *testing.T) {
	fs := acpHomeTestFS(newACPHomeFixture(), "codex")
	fs.capabilitiesVerified, fs.managedRead = true, true
	fs.call = func(_ context.Context, method string, _, _ any) error {
		if method != "host.fs.managedRead" {
			t.Fatal("unsafe fallback")
		}
		return errors.New("private-fixture")
	}
	err := fs.reconcile(context.Background(), acpSetup{ID: "codex"}, nil)
	if !errors.Is(err, errACPHomeRead) || errors.Is(err, errACPManagedConflict) || strings.Contains(err.Error(), "private-fixture") {
		t.Fatal("misclassified transport error")
	}
	fs.profile = "private-fixture"
	issue := fs.conflict(".private-fixture/private-fixture", "文件已变更")
	wrapped := fmt.Errorf("private-fixture: %w", issue)
	_, code, message := classifyACPAuthError(wrapped, "fallback")
	if code != "auth_home_conflict" || message != acpLoginStartMessage(wrapped, "") || strings.Contains(message, "private-fixture") || !strings.Contains(message, acpManagedManifest) {
		t.Fatal("raw runner, profile or path leaked")
	}
}

func TestACPHomeTerminalAndProtocolPreflight(t *testing.T) {
	r := newDeviceTestRig(t)
	ctx := context.Background()
	target, err := r.h.resolveACPLogin(ctx, "tenant", r.space.ID, "codex")
	if err != nil {
		t.Fatal(err)
	}
	target.setup.Managed = map[string]string{"home_native": "1"}
	home := acpProfileHome("codex", target.setup)
	r.fs.put(strings.TrimPrefix(home, "/workspace")+"/.codex/auth.json", `{"tokens":{"access_token":"fixture"}}`)
	pending := false
	if _, err := r.h.startACPLogin(ctx, target, "fixture", &pending); !errors.Is(err, errACPManagedConflict) || pending {
		t.Fatal("terminal preflight retained an uncertain writer", err)
	}
	attempt := &acpTerminalAuthAttempt{target: target, ticket: acpTerminalAuthTicket{acpLoginTicket: target.ticket}}
	if acpTerminalAuthEnvironment(attempt)["CODEX_HOME"] != home+"/.codex" {
		t.Fatal("terminal descriptor changed directory")
	}
	rt := &acpLiveRuntime{manager: r.h.acp, tenantID: "tenant", spaceID: r.space.ID, profileID: "codex", remote: r.h.executionRemote(target.runner, target.exec), loginHome: home, state: map[string]any{"authMethods": []any{map[string]any{"id": "login"}}}}
	for range 2 {
		if _, err := rt.beginAuthentication(ctx, "login"); !errors.Is(err, errACPManagedConflict) {
			t.Fatal("protocol preflight did not release admission", err)
		}
	}
}

func TestACPHomeConcurrentChangeAfterIntent(t *testing.T) {
	fixture := newACPHomeFixture()
	fs := acpHomeTestFS(fixture, "codex")
	pending := false
	fs.onMutate = func(active bool) { pending = active }
	path := "/.zakura/acp/codex/home/.codex/config.toml"
	fs.call = func(ctx context.Context, method string, params, out any) error {
		err := fixture.call(ctx, method, params, out)
		if method == "host.fs.write" && strings.HasSuffix(params.(map[string]any)["path"].(string), acpManagedManifest) {
			fixture.put(path, "custom")
		}
		return err
	}
	setup := acpSetup{ID: "codex", SetupMode: "oauth"}
	err := fs.reconcile(context.Background(), setup, []acpRuntimeFile{{Path: "/workspace" + path, Content: "\n"}})
	if !errors.Is(err, errACPManagedConflict) || pending || fixture.files[path] != "custom" {
		t.Fatal("racing edit lost or confirmed operation quarantined", err)
	}
}

func assertACPHomeReleased(t *testing.T, r *deviceTestRig) {
	t.Helper()
	var n int
	err := r.h.deps.DB.QueryRow(`SELECT (SELECT count(*) FROM acp_profile_auth_locks WHERE space_id=? AND profile_id='codex')+(SELECT count(*) FROM computer_workspace_shared_leases WHERE space_id=?)`, r.space.ID, r.space.ID).Scan(&n)
	if err != nil || n != 0 {
		t.Fatal("unexpected auth or infrastructure claim", n, err)
	}
}

func TestACPHomeManualBridgeReleasesOnConflict(t *testing.T) {
	r := newDeviceTestRig(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	target, err := r.h.resolveACPLogin(ctx, "tenant", r.space.ID, "codex")
	if err != nil {
		t.Fatal(err)
	}
	target.ticket.Nonce = "manual-fixture"
	if err := r.h.acquireACPAuthLock(ctx, "tenant", r.space.ID, "codex", "terminal-pending", target.ticket.Nonce, time.Minute, target.exec); err != nil {
		t.Fatal(err)
	}
	r.fs.put("/.zakura/acp/codex/home/.codex/config.toml", `model_provider="private-fixture"`)
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(5 * time.Second))
	bridge := &workspaceBridge{conn: server, rw: bufio.NewReadWriter(bufio.NewReader(server), bufio.NewWriter(server))}
	done := make(chan struct{})
	go func() { defer close(done); r.h.bridgeACPLogin(ctx, bridge, target) }()
	text, err := readRunnerServerText(bufio.NewReader(client))
	if err != nil || !strings.Contains(text, ".codex/config.toml") || strings.Contains(text, "private-fixture") {
		t.Fatal("unsafe terminal conflict", err)
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("bridge did not finish")
	}
	assertACPHomeReleased(t, r)
}

func TestACPHomeExclusiveCreateRequiredAndRacingLogin(t *testing.T) {
	r := newDeviceTestRig(t)
	ctx := context.Background()
	r.noCreate.Store(true)
	if _, err := r.h.startACPDeviceAttempt(ctx, "user", "tenant", r.space.ID, "codex"); !errors.Is(err, errACPPrivateCreateRequired) {
		t.Fatal("old Runner accepted", err)
	}
	assertACPHomeReleased(t, r)
	r.noCreate.Store(false)
	a := r.start(t)
	r.racingLogin.Store(true)
	r.advance(6 * time.Second)
	a, err := r.h.pollACPDeviceAttempt(ctx, "user", "tenant", r.space.ID, "codex", a.AttemptID)
	if err != nil || a.Status != "error" || !strings.Contains(a.Error, ".codex/auth.json") || r.fs.files["/.zakura/acp/codex/home/.codex/auth.json"] != "concurrent-login" {
		t.Fatal("concurrent account not preserved", err)
	}
	assertACPHomeReleased(t, r)
}
