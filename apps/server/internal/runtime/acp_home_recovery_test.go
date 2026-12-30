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
			// Older versions generated a blank file and included its digest in the receipt.
			if err := fs.save(context.Background(), acpManagedRecord{Version: 1, Files: map[string][]string{name: {acpManagedDigest([]byte("\n"))}}}); err != nil {
				t.Fatal(err)
			}
			path := strings.TrimPrefix(fs.home, "/workspace") + "/" + name
			edit := `model_provider = "custom"`
			fixture.put(path, edit)
			fs.requireReceipt = true
			for _, mode := range []string{"self", "oauth"} {
				setup.SetupMode = mode
				fs.launch = true
				if err := fs.reconcile(context.Background(), setup, nil); err != nil || fixture.files[path] != edit || fixture.writes != 1 {
					t.Fatal("CLI configuration changed or rejected", err)
				}
			}
		})
	}
}

func TestACPHomeLegacyConflictReleasesDevice(t *testing.T) {
	r := newDeviceTestRig(t)
	old := "/.zakura/acp/codex/home/.codex/"
	r.fs.put(old+"auth.json", "unknown")
	a := r.start(t)
	r.fs.put(old+"config.toml", "custom")
	r.complete(t, a)
	if r.fs.files[old+"auth.json"] != "unknown" || r.fs.files[old+"config.toml"] != "custom" || r.fs.removes != 0 {
		t.Fatal("legacy directory changed")
	}
}
func TestACPHomeRecoverySeparation(t *testing.T) {
	r := newDeviceTestRig(t)
	r.complete(t, r.start(t))
	first := r.home(t, "user:user", nil)
	// One login per Space and profile: every member and key uses it.
	if first.candidate || r.home(t, "user:other", nil).candidate || r.home(t, "key:user", nil).candidate || r.home(t, "user:other", nil).fs.home != first.fs.home {
		t.Fatal("Space scope")
	}
	for _, change := range []func(*acpDeviceTarget){func(a *acpDeviceTarget) { a.exec.nodeID = "other" }, func(a *acpDeviceTarget) { a.setup.ID = "grok" }, func(a *acpDeviceTarget) { a.setup.SetupMode = "api_key" }, func(a *acpDeviceTarget) { a.setup.ModelProvider = "zakura" }} {
		if b := r.home(t, "user:user", change); !b.candidate || b.record.ScopeHash == first.record.ScopeHash {
			t.Fatal("cross-scope reuse")
		}
	}
	if r.home(t, "user:user", nil).candidate {
		t.Fatal("returning to native lost login")
	}
	root := strings.TrimPrefix(first.fs.home, "/workspace")
	receipt := r.fs.files[root+"/"+acpManagedManifest]
	r.fs.put(root+"/.codex/config.toml", "custom")
	if r.start(t).Status != "success" || r.home(t, "user:user", nil).fs.home != first.fs.home {
		t.Fatal("native config edit caused a new device challenge")
	}
	a, err := r.h.startDeviceLogin(context.Background(), "user", "tenant", r.space.ID, "codex", true)
	if err != nil {
		t.Fatal(err)
	}
	r.complete(t, a)
	next := r.home(t, "user:user", nil)
	if next.fs.home == first.fs.home || r.fs.files[root+"/.codex/config.toml"] != "custom" {
		t.Fatal("custom config overwritten")
	}
	r.fs.put(strings.TrimPrefix(next.fs.home, "/workspace")+"/"+acpManagedManifest, receipt)
	if r.start(t).Status != "pending" {
		t.Fatal("receipt replay")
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
	target.ticket.Principal = "user:user"
	pending := false
	if _, err := r.h.startACPLogin(ctx, target, "fixture", &pending); err == nil || pending || target.binding == nil {
		t.Fatal("unexpected image admission", err)
	}
	home := target.binding.fs.home
	r.fs.put(strings.TrimPrefix(home, "/workspace")+"/.codex/auth.json", `{"tokens":{"access_token":"fixture"}}`)
	attempt := &acpTerminalAuthAttempt{target: target, ticket: acpTerminalAuthTicket{acpLoginTicket: target.ticket}}
	if acpTerminalAuthEnvironment(attempt)["CODEX_HOME"] != home+"/.codex" {
		t.Fatal("terminal descriptor changed directory")
	}
	rt := &acpLiveRuntime{manager: r.h.acp, tenantID: "tenant", spaceID: r.space.ID, profileID: "codex", remote: r.h.executionRemote(target.runner, target.exec), homeBinding: target.binding, state: map[string]any{"authMethods": []any{map[string]any{"id": "login"}}}}
	finish, err := rt.beginAuthentication(ctx, "login")
	if err != nil {
		t.Fatal("CLI file blocked authentication", err)
	}
	finish()
	if _, err := rt.beginAuthentication(ctx, "login"); !errors.Is(err, errACPManagedConflict) {
		t.Fatal("login target accepted a second writer", err)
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
	setup := acpSetup{ID: "codex", SetupMode: "api_key"}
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
	target.ticket.Principal = "user:user"
	r.noCreate.Store(true)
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
	if err != nil || !strings.Contains(text, "Runner") || strings.Contains(text, "private-fixture") {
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
	if err != nil || a.Status != "error" || !strings.Contains(a.Error, ".codex/auth.json") || !strings.Contains(fmt.Sprint(r.fs.files), "concurrent-login") {
		t.Fatal("concurrent account not preserved", err)
	}
	assertACPHomeReleased(t, r)
}
