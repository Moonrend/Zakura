package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/agent/control"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/go-chi/chi/v5"
)

func TestRunnerSettingsAndLocalUpdate(t *testing.T) {
	d := testDeps(t)
	seedPresenceNode(t, d)
	if err := d.Gorm.Exec(`UPDATE runtime_nodes SET kind='computer' WHERE id='node'`).Error; err != nil {
		t.Fatal(err)
	}
	h := &handler{deps: d, store: NewStore(d), hub: newRunnerHub(d)}
	artifacts := t.TempDir()
	t.Setenv("ZAKURA_AGENT_BINARIES_DIR", artifacts)
	for name, contents := range map[string]string{"VERSION": "v1", "zakura-agent_darwin_arm64": "test bundle"} {
		if err := os.WriteFile(filepath.Join(artifacts, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	d.PublicURL = "https://release.example"
	ctx, cancel := context.WithTimeout(t.Context(), 16*time.Second)
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(h.runnerHubHTTP))
	defer server.Close()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + presenceToken}}})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	read := func(kind string) runnerFrame {
		t.Helper()
		var f runnerFrame
		if err := wsjson.Read(ctx, ws, &f); err != nil || f.Type != kind {
			t.Fatalf("want %s, got %+v, %v", kind, f, err)
		}
		return f
	}
	send := func(f runnerFrame) {
		t.Helper()
		if err := wsjson.Write(ctx, ws, f); err != nil {
			t.Fatal(err)
		}
	}
	reply := func(id, result string) { send(runnerFrame{Type: "res", ID: id, Result: json.RawMessage(result)}) }
	read("welcome")
	probe := read("req")
	if probe.Method != "sys.info" {
		t.Fatal(probe.Method)
	}
	reply(probe.ID, `{"version":"v1","kind":"computer","capabilities":{"nativeMenu":true,"autoUpdate":true}}`)
	config := func(want bool) {
		t.Helper()
		var s control.Settings
		f := read("runner.settings")
		if err := json.Unmarshal(f.Params, &s); err != nil || s.AutoUpdate != want || s.Device != "Runner" || s.Team != "tenant" {
			t.Fatal(s, err)
		}
	}
	config(true)
	router := chi.NewRouter()
	router.Patch("/nodes/{id}", h.patchRuntimeNode)
	patch := func(body string, admin bool, status int) {
		t.Helper()
		r := httptest.NewRequest("PATCH", "/nodes/node", strings.NewReader(body))
		w := httptest.NewRecorder()
		p := httpx.Principal{TenantID: "tenant", Role: "owner", IsPlatformAdmin: admin}
		router.ServeHTTP(w, r.WithContext(httpx.WithPrincipal(r.Context(), p)))
		if w.Code != status || status == 200 && !strings.Contains(w.Body.String(), strings.Trim(body, "{}")) {
			t.Fatalf("HTTP %d %s", w.Code, w.Body.String())
		}
	}
	patch(`{"autoUpdate":false}`, false, 403)
	patch(`{"autoUpdate":"false"}`, true, 400)
	patch(`{"autoUpdate":false}`, true, 200)
	config(false)
	s, err := h.hub.get("node")
	if err != nil || s.autoUpdateEnabled(ctx) {
		t.Fatal("policy ignored", err)
	}
	if err := os.WriteFile(filepath.Join(artifacts, "VERSION"), []byte("v2"), 0600); err != nil {
		t.Fatal(err)
	}
	h.autoUpdateRunner(s)
	send(runnerFrame{Type: "update.request", ID: "other", Params: json.RawMessage(`{"url":"https://bad.example"}`)})
	if read("update.status").ID != "downloading" {
		t.Fatal("request failed")
	}
	probe = read("req")
	if probe.Method != "sys.info" {
		t.Fatal(probe.Method)
	}
	if h.queueBundledUpdate(s, "v2", false) {
		t.Fatal("duplicate update queued")
	}
	reply(probe.ID, `{"goos":"darwin","goarch":"arm64"}`)
	update := read("req")
	var args struct {
		URL, Version string
		Automatic    bool
	}
	if err := json.Unmarshal(update.Params, &args); err != nil || update.Method != "sys.update" || args.Automatic || args.Version != "v2" || !strings.HasPrefix(args.URL, d.PublicURL+"/api/runtime-nodes/agent-binaries/darwin/arm64?") {
		t.Fatal("unexpected update", args, err)
	}
	reply(update.ID, `{"ok":true,"alreadyCurrent":true}`)
	if read("update.status").ID != "current" {
		t.Fatal("missing status")
	}
	clearJobs := func() {
		runnerUpdateJobs.Lock()
		defer runnerUpdateJobs.Unlock()
		for id, j := range runnerUpdateJobs.values {
			if j.NodeID == s.nodeID && j.bundled {
				delete(runnerUpdateJobs.values, id)
			}
		}
	}
	clearJobs()
	defer clearJobs()
	patch(`{"autoUpdate":true}`, true, 200)
	config(true)
	if !s.autoUpdateEnabled(ctx) {
		t.Fatal("policy was not restored")
	}
	if read("update.status").ID != "downloading" {
		t.Fatal("cloud did not trigger an update")
	}
	probe = read("req")
	if probe.Method != "sys.info" {
		t.Fatal(probe.Method)
	}
	// Disable between starting the job and resolving the download ticket.
	patch(`{"autoUpdate":false}`, true, 200)
	config(false)
	reply(probe.ID, `{"goos":"darwin","goarch":"arm64"}`)
	if read("update.status").ID != "failed" {
		t.Fatal("sent an automatic update after disabling policy")
	}
	// An old updater signs the first new binary ad hoc. Only a matching
	// post-restart digest can authorize the one-time migration of that release.
	for _, repeat := range []bool{false, true} {
		clearJobs()
		if !h.queueBundledUpdate(s, "v2", false) {
			t.Fatal("could not queue migration update")
		}
		if read("update.status").ID != "downloading" {
			t.Fatal("missing migration update")
		}
		reply(read("req").ID, `{"goos":"darwin","goarch":"arm64"}`)
		first := read("req")
		reply(first.ID, `{"ok":true,"installedSha256":"legacy"}`)
		probe := read("req")
		if probe.Method != "sys.info" {
			t.Fatal("missing legacy digest check")
		}
		reply(probe.ID, `{"goos":"darwin","sha256":"legacy","macSigningMigration":true}`)
		second := read("req")
		if second.Method != "sys.update" || string(first.Params) != string(second.Params) {
			t.Fatal("migration changed the requested artifact")
		}
		reply(second.ID, `{"ok":true,"installedSha256":"stable"}`)
		probe = read("req")
		if probe.Method != "sys.info" {
			t.Fatal("missing migrated digest check")
		}
		want := "completed"
		if repeat {
			want = "failed"
			reply(probe.ID, `{"goos":"darwin","sha256":"stable","macSigningMigration":true}`)
		} else {
			reply(probe.ID, `{"goos":"darwin","sha256":"stable"}`)
		}
		if got := read("update.status").ID; got != want {
			t.Fatalf("migration got %q, want %q", got, want)
		}
	}
}
