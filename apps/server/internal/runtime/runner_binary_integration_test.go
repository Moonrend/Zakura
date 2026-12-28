package runtime

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
)

// A real binary and temporary control plane exercise the generated CLI contract
// without installing a service, binding a real node or contacting Docker.
func TestRunnerDownloadedAgentConnects(t *testing.T) {
	t.Setenv("ZAKURA_DEV_HTTP", "")
	d := testDeps(t)
	d.DevHTTP = false
	seedTenant(t, d, "tenant")
	token := "rnr_downloaded-fixture"
	sum := sha256.Sum256([]byte(token))
	if err := d.Gorm.Exec(`INSERT INTO runtime_nodes(id,tenant_id,name,slug,kind,status,token_hash,storage_root,created_at,updated_at) VALUES('fixture','tenant','fixture','fixture','computer','offline',?,'unused','before','before')`, hex.EncodeToString(sum[:])).Error; err != nil {
		t.Fatal(err)
	}
	artifacts := t.TempDir()
	t.Setenv("ZAKURA_AGENT_BINARIES_DIR", artifacts)
	ext := ""
	if goruntime.GOOS == "windows" {
		ext = ".exe"
	}
	artifact := filepath.Join(artifacts, fmt.Sprintf("zakura-agent_%s_%s%s", goruntime.GOOS, goruntime.GOARCH, ext))
	build := exec.Command("go", "build", "-buildvcs=false", "-o", artifact, "./cmd/zakura-agent")
	build.Dir = filepath.Join("..", "..", "..", "agent")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fixture: %v %s", err, output)
	}
	h := &handler{deps: d, store: NewStore(d), hub: newRunnerHub(d)}
	router := chi.NewRouter()
	router.Get("/api/runtime-nodes/hub", h.runnerHubHTTP)
	router.Get("/api/runtime-nodes/agent-binaries/{os}/{arch}", h.runtimeAgentBinary)
	pki := newNodePKI(t)
	_, clientPath := pki.client(t, "fixture", time.Now().Add(time.Hour))
	server := testTLSServer(t, router, pki.public)
	var upgrades atomic.Int32
	hub := testTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS.Version != tls.VersionTLS13 || len(r.TLS.VerifiedChains) == 0 {
			t.Error("unverified connection")
			return
		}
		upgrades.Add(1)
		router.ServeHTTP(w, r)
	}), pki.hub)
	req, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/api/runtime-nodes/agent-binaries/%s/%s", server.URL, goruntime.GOOS, goruntime.GOARCH), nil)
	req.Header.Set("Authorization", "Bearer "+token)
	response, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatalf("download status: %d", response.StatusCode)
	}
	dest := filepath.Join(t.TempDir(), "zakura-agent"+ext)
	file, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY, 0700)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(file, response.Body)
	_ = file.Close()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	root := t.TempDir()
	process := exec.CommandContext(ctx, dest, "-server", hub.URL, "-kind", "computer", "-data", root)
	process.Env = append(os.Environ(), "ZAKURA_AGENT_TOKEN="+token, "ZAKURA_AGENT_CA_FILE="+pki.trust, "ZAKURA_AGENT_CERT_FILE="+clientPath, "ZAKURA_AGENT_KEY_FILE="+clientPath, "ZAKURA_SANDBOX_ENABLED=0", "ZAKURA_DOCKER="+filepath.Join(t.TempDir(), "no-docker"))
	process.Env = append(process.Env, "ZAKURA_AGENT_INSTANCE=fixture.example", "ZAKURA_DISABLE_SELF_UPDATE=")
	if err := process.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- process.Wait() }()
	defer func() {
		cancel()
		select {
		case <-exited:
		case <-time.After(3 * time.Second):
			t.Error("Agent fixture did not terminate")
		}
	}()
	var session *runnerSession
	deadline := time.NewTimer(8 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for session == nil {
		select {
		case err := <-exited:
			t.Fatalf("Agent exited before connect: %v", err)
		case <-deadline.C:
			t.Fatal("downloaded Agent did not connect")
		case <-tick.C:
			session, _ = h.hub.get("fixture")
		}
	}
	d.PublicURL = server.URL
	target, digest, err := h.bundledRunnerUpdate(ctx, session)
	if err != nil {
		t.Fatal(err)
	}
	download, err := server.Client().Get(target)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.New()
	_, err = io.Copy(hash, download.Body)
	download.Body.Close()
	if err != nil || download.StatusCode != 200 || hex.EncodeToString(hash.Sum(nil)) != digest {
		t.Fatalf("bundled update digest mismatch, status=%d err=%v", download.StatusCode, err)
	}
	var update struct{ AlreadyCurrent bool }
	if err = session.call(ctx, "sys.update", map[string]any{"url": target, "sha256": digest, "restart": true}, &update); err != nil || !update.AlreadyCurrent {
		t.Fatalf("verified binary rejected: %+v %v", update, err)
	}
	var info struct{ StorageRoot, Kind string }
	if err := session.call(context.Background(), "sys.info", map[string]any{}, &info); err != nil || info.StorageRoot != root || info.Kind != "computer" {
		t.Fatalf("sys.info: %#v %v", info, err)
	}
	before := session.lastSeen.Load()
	// A buffered ticker value can predate the preceding RPC. Send the ping in
	// a later millisecond so lastSeen can distinguish it from that response.
	for time.Now().UnixMilli() <= before {
		<-tick.C
	}
	heartbeatDeadline := time.NewTimer(8 * time.Second)
	defer heartbeatDeadline.Stop()
	if err := session.writeJSON(runnerFrame{Type: "ping", ID: "fixture-beat"}); err != nil {
		t.Fatal(err)
	}
	for session.lastSeen.Load() <= before {
		select {
		case <-heartbeatDeadline.C:
			t.Fatal("Agent did not answer heartbeat")
		case <-tick.C:
		}
	}
	record, err := h.runnerRecord(ctx, "fixture", session.tokenHash)
	if err != nil {
		t.Fatal(err)
	}
	node := h.projectRuntimeNode(record)
	if node["status"] != "online" || node["lastSeenAt"] != runtimeTimeString(time.UnixMilli(session.lastSeen.Load())) {
		t.Fatalf("pong not visible: %v", node)
	}
	command := []string{"/bin/sh", "-c", "printf downloaded-exec"}
	if goruntime.GOOS == "windows" {
		command = []string{"cmd.exe", "/c", "echo downloaded-exec"}
	}
	var result struct{ Stdout string }
	if err := session.call(context.Background(), "host.exec", map[string]any{"command": command}, &result); err != nil || result.Stdout == "" {
		t.Fatalf("exec: %#v %v", result, err)
	}
	if upgrades.Load() != 1 {
		t.Fatal("RPC opened extra connections")
	}
	start := time.Now()
	session.close(fmt.Errorf("test disconnection"))
	for {
		select {
		case <-deadline.C:
			t.Fatal("no reconnect after TLS close")
		case <-tick.C:
			next, err := h.hub.get("fixture")
			if err != nil || next == session {
				continue
			}
			if err = next.call(ctx, "sys.info", map[string]any{}, &info); err != nil || upgrades.Load() != 2 {
				t.Fatalf("reconnect: %d upgrades, %v", upgrades.Load(), err)
			}
			t.Logf("TLS 1.3 mTLS: %d upgrades; reconnect to successful RPC: %s", upgrades.Load(), time.Since(start))
			if goruntime.GOOS != "windows" {
				// Publish a new bundle and run the same automatic check used at
				// admission. No manually scheduled update or installed service.
				update := exec.Command("go", "build", "-buildvcs=false", "-ldflags", "-X github.com/Moonrend/Zakura/apps/agent/internal/sys.Version=next123", "-o", artifact, "./cmd/zakura-agent")
				update.Dir = build.Dir
				if out, err := update.CombinedOutput(); err != nil {
					t.Fatalf("build update: %v %s", err, out)
				}
				if err := os.WriteFile(filepath.Join(artifacts, "VERSION"), []byte("next123\n"), 0600); err != nil {
					t.Fatal(err)
				}
				h.autoUpdateRunner(next)
				h.autoUpdateRunner(next)
				timeout := time.After(15 * time.Second)
				for {
					select {
					case <-timeout:
						t.Fatal("automatic upgrade never verified the new binary")
					case <-tick.C:
					}
					runnerUpdateJobs.RLock()
					var job runnerUpdateJob
					for _, j := range runnerUpdateJobs.values {
						if j.automatic && j.NodeID == "fixture" {
							job = j
						}
					}
					runnerUpdateJobs.RUnlock()
					if job.FinishedAt == nil {
						continue
					}
					current, err := h.hub.get("fixture")
					if err != nil || current.info.Load().Version != "next123" || job.Phase != "completed" || upgrades.Load() != 3 {
						t.Fatalf("automatic upgrade: %+v %v", job, err)
					}
					runnerUpdateJobs.Lock()
					delete(runnerUpdateJobs.values, job.ID)
					runnerUpdateJobs.Unlock()
					break
				}
			}
			cancel()
			return
		}
	}
}
