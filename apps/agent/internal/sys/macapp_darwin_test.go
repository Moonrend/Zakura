package sys

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMacAppSignedUpdateAndRollback(t *testing.T) {
	t.Setenv("ZAKURA_DEV_HTTP", "1")
	t.Setenv("ZAKURA_AGENT_MENU", "1")
	t.Setenv("ZAKURA_DISABLE_SELF_UPDATE", "")
	home := t.TempDir()
	parent := filepath.Join(home, "Applications", "Zakura", "zakura-agent-computer-test")
	if err := os.MkdirAll(parent, 0700); err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(parent, "Zakura Runner.app")
	bin := filepath.Join(app, macExecutable)
	// Use the test executable as the prior release and a real agent as the update.
	if err := InstallMacApp(app); err != nil {
		t.Fatal(err)
	}
	requirement := func() string {
		out, err := exec.Command("/usr/bin/codesign", "-d", "-r-", app).CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		_, req, ok := strings.Cut(string(out), "designated => ")
		if !ok || !strings.Contains(req, `identifier "dev.zakura.runner" and certificate leaf = H"`) || strings.Contains(req, "cdhash") {
			t.Fatalf("expected a certificate-bound identity, got %s", out)
		}
		return strings.TrimSpace(req)
	}
	before := requirement()
	if info, err := os.Stat(filepath.Join(parent, macSigningFile)); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("expected a private signing identity", err)
	}
	old, err := fileSHA256(bin)
	if err != nil || installedRelease(bin, old) != currentSHA256() {
		t.Fatal("invalid original bundle", err)
	}
	data := agentFixture(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(data) }))
	defer server.Close()
	u := &updater{binary: func() (string, error) { return bin, nil }, runningSHA: func() string { return old }, idleTimeout: 5 * time.Second,
		restart: func(string, string) error { return errors.New("simulate exec failure") }}
	p := UpdateParams{URL: server.URL, SHA256: digest(data), Restart: true}
	r, err := u.apply(t.Context(), p, nil)
	if err != nil || !r.Restarting || !validSHA256(r.InstalledSHA256) || r.InstalledSHA256 == p.SHA256 {
		t.Fatal("expected signed replacement", r, err)
	}
	if installedRelease(bin, old) != "" || installedRelease(bin, r.InstalledSHA256) != p.SHA256 {
		t.Fatal("release must match running image")
	}
	if after := requirement(); after != before {
		t.Fatalf("Runner identity changed on update: %s", after)
	}
	if err := codesign(t.Context(), "--verify", "--strict", "-R="+before, app); err != nil {
		t.Fatalf("new binary does not satisfy the original designated requirement: %v", err)
	}
	if err := exec.CommandContext(t.Context(), bin, "-h").Run(); err != nil {
		t.Fatal("cannot launch the signed replacement", err)
	}
	next := &updater{binary: u.binary, runningSHA: func() string { return r.InstalledSHA256 }}
	if current, err := next.apply(t.Context(), p, nil); err != nil || !current.AlreadyCurrent {
		t.Fatal("duplicate update", current, err)
	}
	r.afterReply()
	if u.errorMessage() == "" || installedRelease(bin, old) != currentSHA256() || requirement() != before {
		t.Fatal("failed to restore previous signed app")
	}
	if err := os.WriteFile(filepath.Join(app, "Contents/Resources/Release"), []byte(p.SHA256), 0600); err != nil {
		t.Fatal(err)
	}
	if installedRelease(bin, old) != "" {
		t.Fatal("accepted modified release resource")
	}
	t.Setenv("HOME", home)
	if err := RemoveMacApp(app); err != nil {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(parent); err != nil || len(files) != 0 {
		t.Fatal("unexpected leftovers", files, err)
	}
}

func TestMacAppMigratesAdHocOnceAndRejectsIdentityLoss(t *testing.T) {
	t.Setenv("ZAKURA_AGENT_MENU", "1")
	t.Setenv("ZAKURA_AGENT_KIND", "computer")
	t.Setenv("ZAKURA_DEV_HTTP", "1")
	t.Setenv("ZAKURA_DISABLE_SELF_UPDATE", "")
	parent := filepath.Join(t.TempDir(), "zakura-agent-computer-test")
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(parent, "Zakura Runner.app")
	key := filepath.Join(parent, macSigningFile)
	data := agentFixture(t)
	src := filepath.Join(parent, "release")
	if err := os.WriteFile(src, data, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := installBundle(t.Context(), app, src, digest(data)); err != nil {
		t.Fatal(err)
	}
	if err := codesign(t.Context(), "--force", "--sign", "-", app); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(app, macExecutable)
	old, err := fileSHA256(bin)
	if err != nil || !needsMacSigningMigration(bin, old) || needsMacSigningMigration(bin, digest(data)) {
		t.Fatal("migration must match the legacy process", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(data) }))
	defer server.Close()
	u := &updater{binary: func() (string, error) { return bin, nil }, runningSHA: func() string { return old }, idleTimeout: 5 * time.Second}
	result, err := u.apply(t.Context(), UpdateParams{URL: server.URL, SHA256: digest(data)}, nil)
	if err != nil || result.AlreadyCurrent || !result.OK || needsMacSigningMigration(bin, result.InstalledSHA256) {
		t.Fatal("same-release migration failed", result, err)
	}
	req, err := macRequirement(t.Context(), app)
	if err != nil || req == "" {
		t.Fatal("missing stable identity", err)
	}
	if err := InstallMacApp(app); err != nil {
		t.Fatal("reinstall", err)
	}
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	if err := InstallMacApp(app); err == nil {
		t.Fatal("silently regenerated missing identity")
	}
	other := filepath.Join(parent, "other")
	if err := os.WriteFile(other, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, key); err != nil {
		t.Fatal(err)
	}
	if err := InstallMacApp(app); err == nil {
		t.Fatal("accepted symlink signing record")
	}
	assertFile(t, other, []byte("private"))
	if err := codesign(t.Context(), "--verify", "--strict", "-R="+req, app); err != nil {
		t.Fatal("lost prior installation", err)
	}
}
