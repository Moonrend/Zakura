package sys

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMacAppSignedUpdateAndRollback(t *testing.T) {
	t.Setenv("ZAKURA_DEV_HTTP", "1")
	t.Setenv("ZAKURA_AGENT_MENU", "1")
	t.Setenv("ZAKURA_DISABLE_SELF_UPDATE", "")
	parent := filepath.Join(t.TempDir(), "zakura-agent-computer-test")
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(parent, "Zakura Runner.app")
	bin := filepath.Join(app, macExecutable)
	// Use the test executable as the prior release and a real agent as the update.
	if err := InstallMacApp(app); err != nil {
		t.Fatal(err)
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
	next := &updater{binary: u.binary, runningSHA: func() string { return r.InstalledSHA256 }}
	if current, err := next.apply(t.Context(), p, nil); err != nil || !current.AlreadyCurrent {
		t.Fatal("duplicate update", current, err)
	}
	r.afterReply()
	if u.errorMessage() == "" || installedRelease(bin, old) != currentSHA256() {
		t.Fatal("failed to restore previous signed app")
	}
	if err := os.WriteFile(filepath.Join(app, "Contents/Resources/Release"), []byte(p.SHA256), 0600); err != nil {
		t.Fatal(err)
	}
	if installedRelease(bin, old) != "" {
		t.Fatal("accepted modified release resource")
	}
	for _, path := range []string{app, app + ".bak"} {
		if err := removeBundle(path); err != nil {
			t.Fatal(err)
		}
	}
	if files, err := os.ReadDir(parent); err != nil || len(files) != 0 {
		t.Fatal("unexpected leftovers", files, err)
	}
}
