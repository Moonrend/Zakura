// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

func TestACPManagedRoundTrips(t *testing.T) {
	for _, fast := range []bool{false, true} {
		t.Run(fmt.Sprintf("managedRead=%t", fast), func(t *testing.T) {
			fixture := newACPHomeFixture()
			fs := acpHomeTestFS(fixture, "codex")
			setup := acpSetup{ID: "codex", SetupMode: "api_key", ModelProvider: "native", Managed: map[string]string{"api_key": "fixture", "base_url": "https://example.invalid/v1", "model": "fixture"}}
			files, _ := acpRuntimeFiles(fs.home, setup, nil, "")
			calls := 0
			fs.call = func(ctx context.Context, method string, params, out any) error {
				calls++
				if fast && method == "sys.info" {
					return json.Unmarshal([]byte(`{"capabilities":{"privateAtomicFS":true,"filesystemNoFollowStat":true,"managedReadV1":true}}`), out)
				}
				if fast && method == "host.fs.managedRead" {
					name := params.(map[string]any)["path"].(string)
					content, exists := fixture.files[name]
					data, _ := json.Marshal(map[string]any{"exists": exists, "mode": "-rw-------", "base64": base64.StdEncoding.EncodeToString([]byte(content))})
					return json.Unmarshal(data, out)
				}
				return fixture.call(ctx, method, params, out)
			}
			for _, phase := range []string{"cold", "warm"} {
				calls = 0
				writes := fixture.writes
				if err := fs.reconcile(context.Background(), setup, files); err != nil {
					t.Fatal(err)
				}
				if phase == "warm" && (fixture.writes != writes || fast && calls > 5) {
					t.Fatalf("unchanged files cost %d calls and %d writes", calls, fixture.writes-writes)
				}
				t.Logf("%s roundTrips=%d writes=%d projected40msRTT=%s", phase, calls, fixture.writes-writes, time.Duration(calls)*40*time.Millisecond)
			}
		})
	}
}

// Opt in with an absolute path to a local zakura-agent build. Only the local
// registry image, a private temporary workspace, no pull, no network, no keys.
func TestACPPerformanceDocker(t *testing.T) {
	binary := os.Getenv("ZAKURA_ACP_TEST_AGENT")
	if !filepath.IsAbs(binary) {
		t.Skip("set ZAKURA_ACP_TEST_AGENT to a local build")
	}
	docker, err := exec.LookPath("docker")
	if err != nil {
		t.Fatal(err)
	}
	image := acpAdapterImage("codex", "")
	if err := exec.Command(docker, "image", "inspect", image).Run(); err != nil {
		t.Fatalf("requires local %s", image)
	}
	dir := t.TempDir()
	label := "zakura.perf=" + filepath.Base(dir) + fmt.Sprint(time.Now().UnixNano())
	list := func() []string {
		out, e := exec.Command(docker, "ps", "-aq", "--no-trunc", "--filter", "label="+label).Output()
		if e != nil {
			t.Error(e)
		}
		return strings.Fields(string(out))
	}
	// Project mounts create Zakura's workspace volume over this test's root.
	t.Cleanup(func() {
		out, _ := exec.Command(docker, "volume", "ls", "-q", "--filter", "label=zakura.purpose=workspace-root").Output()
		for _, name := range strings.Fields(string(out)) {
			device, _ := exec.Command(docker, "volume", "inspect", "--format", "{{index .Options \"device\"}}", name).Output()
			real, _ := filepath.EvalSymlinks(dir)
			if d := strings.TrimSpace(string(device)); strings.HasPrefix(d, dir) || real != "" && strings.HasPrefix(d, real) {
				_ = exec.Command(docker, "volume", "rm", "-f", name).Run()
			}
		}
	})
	// Runs last (after the agent is killed and the manager closed). A docker
	// run in flight when the agent died can still create a container, so
	// sweep until two consecutive sweeps find nothing.
	t.Cleanup(func() {
		for empty := 0; empty < 2; {
			ids := list()
			if len(ids) == 0 {
				empty++
			} else {
				empty = 0
			}
			for _, id := range ids {
				if err := exec.Command(docker, "rm", "-fv", id).Run(); err != nil {
					t.Error(err)
				}
			}
			time.Sleep(500 * time.Millisecond)
		}
	})
	shim := filepath.Join(dir, "docker")
	if err := os.WriteFile(shim, []byte(`#!/bin/sh
set -eu
printf '%s\n' "$1" >> "$LOG"
case "$1" in
 version|image) ;;
 run) shift
   case " $* " in *" /home/acp:"*) ;; *) set -- --tmpfs /home/acp "$@" ;; esac
   exec "$DOCKER" run --network none --pull=never --label "$LABEL" "$@" ;;
 inspect|attach|exec|stop|rm|start|restart|kill)
   ok=false
   for arg in "$@"; do
     case "$arg" in *[!0-9a-f]*|'') continue ;; esac
     if [ "${#arg}" = 64 ] && grep -Fxq "$arg" "$IDS"; then ok=true; break; fi
   done
   if [ "$ok" != true ]; then
     if [ "$1" != inspect ]; then exit 92; fi
     "$DOCKER" ps -aq --no-trunc --filter "label=$LABEL" > "$IDS.$$"
     mv "$IDS.$$" "$IDS"
     grep -Fxq "$2" "$IDS" || exit 93
   fi ;;
 volume)
   case "$2:$3" in inspect:zakura-ws-*) ;; create:*) ;; *) exit 95 ;; esac ;;
 *) exit 94 ;;
esac
exec "$DOCKER" "$@"
`), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZAKURA_ACP_WARM_TTL", "2s")
	t.Setenv("ZAKURA_ACP_IDLE_TTL", "15m")
	h, ctx, a, _ := acpTaskFixture(t, false, nil, func(map[string]any) string { return textCompletion("unused") })
	// Container names derive from IDs. Make them unique per run so a leftover
	// from an interrupted run can never collide with this one.
	runPrefix, nextID := fmt.Sprintf("p%x-", time.Now().UnixNano()), h.deps.NewID
	h.deps.NewID = func() string { return runPrefix + nextID() }
	if err := h.saveSpaceACP(ctx, "tenant", a.SpaceID, map[string]any{"agents": map[string]any{"codex": map[string]any{"enabled": true, "setupMode": "oauth", "modelProvider": "native"}}}); err != nil {
		t.Fatal(err)
	}
	h.deps.DevHTTP = false
	pki := newNodePKI(t)
	_, clientPath := pki.client(t, "node", time.Now().Add(time.Hour))
	srv := testTLSServer(t, http.HandlerFunc(h.runnerHubHTTP), pki.hub)
	cmd := exec.Command(binary, "-server", srv.URL, "-data", filepath.Join(dir, "data"))
	logPath := filepath.Join(dir, "calls")
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"),
		"ZAKURA_AGENT_TOKEN=rnr_acp-task", "ZAKURA_AGENT_CA_FILE=" + pki.trust,
		"ZAKURA_AGENT_CERT_FILE=" + clientPath, "ZAKURA_AGENT_KEY_FILE=" + clientPath,
		"ZAKURA_DOCKER=" + shim, "DOCKER=" + docker, "LABEL=" + label,
		"IDS=" + filepath.Join(dir, "ids"), "LOG=" + logPath,
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	t.Cleanup(h.acp.closeAll)
	ctx, cancel := context.WithTimeout(ctx, 80*time.Second)
	defer cancel()
	for start := time.Now(); ; {
		if _, err := h.hub.get("node"); err == nil {
			t.Log("connect", time.Since(start))
			break
		}
		if time.Since(start) > 8*time.Second {
			t.Fatal("agent not connected")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if os.Getenv("ZAKURA_ACP_TEST_EXISTING_HOME") == "1" {
		runner, _ := h.hub.get("node")
		if err := runner.call(ctx, "host.fs.mkdir", map[string]string{"spaceId": a.SpaceID, "path": "/.zakura/acp/codex/home/.codex"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	actor, _ := httpx.PrincipalFrom(ctx)
	actor.SessionID = "local-test-login"
	ctx = httpx.WithPrincipal(ctx, actor)
	// ZAKURA_ACP_TEST_PROJECT measures a project-scoped mount.
	project := os.Getenv("ZAKURA_ACP_TEST_PROJECT")
	if project != "" {
		runner, _ := h.hub.get("node")
		if err := runner.call(ctx, "host.fs.mkdir", map[string]string{"spaceId": a.SpaceID, "path": "/" + project}, nil); err != nil {
			t.Fatal(err)
		}
	}
	newSession := func() string {
		s, e := h.store.CreateSession(ctx, "tenant", actor.UserID, a.ID, Session{Kind: "acp", Project: optionalString(project), Origin: raw(map[string]string{"acpProfileId": "codex"})})
		if e != nil {
			t.Fatal(e)
		}
		return s.ID
	}
	ensure := func(sid string) *acpLiveRuntime {
		rt, e := h.acp.ensure(ctx, "tenant", a.ID, sid)
		if e != nil {
			t.Error(e)
			return nil
		}
		return rt
	}
	sid := newSession()
	start := time.Now()
	rt := ensure(sid)
	if rt == nil {
		return
	}
	warm := h.acp.warm.limit > 0
	if (rt.shell != nil) != warm || rt.snapshot()["state"] != "auth_required" {
		t.Fatalf("unexpected cold state %v shell=%t", rt.snapshot()["state"], rt.shell != nil)
	}
	if warm {
		otherLogin := actor
		otherLogin.SessionID = "other-login"
		if _, err := h.acp.ensure(httpx.WithPrincipal(ctx, otherLogin), "tenant", a.ID, sid); err == nil {
			t.Fatal("live adapter leaked across login sessions")
		}
	}
	if project != "" {
		// Only volume subpath mounts below /workspace: never a plain bind of an
		// agent-writable path, never the whole workspace.
		out, err := exec.Command(docker, "inspect", "--format", "{{range .Mounts}}{{.Type}}:{{.Destination}} {{end}}", rt.containerID).Output()
		mounts := strings.Fields(string(out))
		binds := slices.ContainsFunc(mounts, func(m string) bool { return strings.HasPrefix(m, "bind:/workspace") })
		if err != nil || binds || slices.Contains(mounts, "volume:/workspace") || !slices.Contains(mounts, "volume:/workspace/"+project) || rt.snapshot()["confined"] != true {
			t.Fatalf("project mount %v %v confined=%v", mounts, err, rt.snapshot()["confined"])
		}
		t.Log("mounts", mounts)
	}
	original := rt
	// The fixture has no real login, so its fresh HOME stays an unpublished
	// candidate and every reconnect would get a new one (a different warm
	// domain, by design). Publish it as a completed login would.
	if warm && rt.homeBinding != nil && rt.homeBinding.candidate {
		exec, err := resolveACPHost(ctx, h, "tenant", a.ID, sid)
		if err != nil {
			t.Fatal(err)
		}
		token := h.store.id()
		if err := h.acquireACPTransientAuthLock(ctx, "tenant", a.SpaceID, "codex", "protocol", token, workspaceLeaseDuration, exec); err != nil {
			t.Fatal(err)
		}
		if err := h.confirmACPHome(ctx, rt.homeBinding, token); err != nil {
			t.Fatal(err)
		}
		if err := h.releaseACPAuthLock(ctx, "tenant", a.SpaceID, "codex", token); err != nil {
			t.Fatal(err)
		}
	}
	t.Log("cold", time.Since(start), rt.snapshot()["state"], "containers", len(list()))
	// ZAKURA_ACP_TEST_SHUTDOWN=1: the shutdown cleanup with three live adapters.
	if os.Getenv("ZAKURA_ACP_TEST_SHUTDOWN") == "1" {
		for range 2 {
			if ensure(newSession()) == nil {
				return
			}
		}
		before := len(list())
		cleanup, cancel := context.WithTimeout(context.Background(), acpShutdownCleanupBudget)
		started := time.Now()
		h.acp.shutdown(cleanup)
		cancel()
		t.Log("shutdown cleanup", time.Since(started), "containers", before, "->", len(list()))
		return
	}
	// ZAKURA_ACP_TEST_STANDBY=1: a new conversation adopting the Space standby.
	if os.Getenv("ZAKURA_ACP_TEST_STANDBY") == "1" {
		if err := h.saveSpaceACP(ctx, "tenant", a.SpaceID, map[string]any{"defaultRuntime": "codex", "agents": map[string]any{"codex": map[string]any{"enabled": true, "setupMode": "oauth", "modelProvider": "native"}}}); err != nil {
			t.Fatal(err)
		}
		pool := h.acp.standbys()
		key := acpStandbyKey{tenant: "tenant", space: a.SpaceID, profile: "codex", actor: acpSpaceHomeActor(a.SpaceID), project: project}
		for round := 0; round < 3; round++ {
			for deadline := time.Now().Add(60 * time.Second); !pool.hasLive(key); time.Sleep(20 * time.Millisecond) {
				pool.ensure(ctx, "tenant", a.SpaceID, project)
				if time.Now().After(deadline) {
					t.Fatal("standby not ready")
				}
			}
			start = time.Now()
			adopted := ensure(newSession())
			if adopted == nil || !adopted.adopted.Load() {
				t.Fatal("not adopted")
			}
			t.Log("standby ready", time.Since(start), adopted.snapshot()["state"])
			_ = adopted.close(nil)
		}
		return
	}
	start = time.Now()
	for i := 0; i < 10; i++ {
		if ensure(sid) != rt {
			t.Fatal("missed hot process")
		}
	}
	t.Log("hot mean", time.Since(start)/10)
	start = time.Now()
	rt, err = h.reconnectACP(ctx, actor, a.ID, sid)
	if err != nil {
		t.Fatal(err)
	}
	t.Log("reconnect", time.Since(start), "containers", len(list()), "homeChanged", original.homeBinding != nil && rt.homeBinding != nil && original.homeBinding.fs.home != rt.homeBinding.fs.home, "candidate", rt.homeBinding != nil && rt.homeBinding.candidate)
	if original.processID == rt.processID || (original.containerID == rt.containerID) != warm || len(list()) != 1 {
		t.Fatal("reconnect did not replace the process or preserve expected container count")
	}
	scoped := func(id, verb string, args ...string) {
		t.Helper()
		if !slices.Contains(list(), id) {
			t.Fatal("unowned test container")
		}
		if out, e := exec.Command(docker, append([]string{verb, id}, args...)...).CombinedOutput(); e != nil {
			t.Fatalf("%s: %s %v", verb, out, e)
		}
	}
	if warm {
		scoped(rt.containerID, "exec", "/bin/sh", "-c", "touch /tmp/previous-turn /home/acp/previous-turn")
	}
	start = time.Now()
	if err := rt.close(nil); err != nil {
		t.Fatal(err)
	}
	t.Log("close before switch", time.Since(start))
	next := newSession()
	start = time.Now()
	other := ensure(next)
	if other == nil {
		return
	}
	t.Log("switch", time.Since(start), "sameContainer", other.containerID == rt.containerID)
	if other == rt || other.processID == rt.processID || (other.containerID == rt.containerID) != warm {
		t.Fatal("unexpected session sharing")
	}
	if warm {
		scoped(other.containerID, "exec", "/bin/sh", "-c", "test ! -e /tmp/previous-turn && test ! -e /home/acp/previous-turn")
	}
	if err := other.close(nil); err != nil {
		t.Fatal(err)
	}
	ids := []string{newSession(), newSession()}
	var wg sync.WaitGroup
	start = time.Now()
	results := make([]*acpLiveRuntime, 3)
	for i, id := range []string{ids[0], ids[0], ids[1]} {
		wg.Add(1)
		go func() { defer wg.Done(); results[i] = ensure(id) }()
	}
	wg.Wait()
	t.Log("concurrent", time.Since(start), "containers", len(list()))
	if results[0] == nil || results[2] == nil || results[0] != results[1] || results[0].containerID == results[2].containerID || results[0].processID == results[2].processID || len(list()) != 2 {
		t.Fatal("concurrent session isolation or deduplication failed")
	}
	calls, _ := os.ReadFile(logPath)
	counts := map[string]int{}
	for _, c := range strings.Fields(string(calls)) {
		counts[c]++
	}
	t.Log("docker CLI", counts)
	// A project start adds one exec per launch to verify its mounts.
	execs := 5
	if project != "" {
		execs = 10
	}
	if warm && (counts["run"] != 2 || counts["exec"] != execs) || !warm && counts["run"] != 5 {
		t.Fatal("unexpected launch count")
	}
	if warm {
		prev := results[0]
		for _, verb := range []string{"stop", "rm"} {
			if err := prev.close(nil); err != nil {
				t.Fatal(err)
			}
			if verb == "rm" {
				scoped(prev.containerID, "stop")
			}
			scoped(prev.containerID, verb)
			start = time.Now()
			fresh := ensure(newSession())
			if fresh == nil || fresh.containerID == prev.containerID || len(list()) != 2 {
				t.Fatal("invalid shell not rebuilt")
			}
			t.Log("recover", verb, time.Since(start))
			prev = fresh
		}
		prev.mu.Lock()
		timer := prev.idleTimer
		prev.mu.Unlock()
		if timer == nil {
			t.Fatal("live idle timer missing")
		}
		if _, err := h.closeACPIfIdle(ctx, actor, a.ID, prev.sid, prev, timer); err != nil {
			t.Fatal(err)
		}
		if prev.snapshot()["state"] != "closed" {
			t.Fatal("did not close idle process")
		}
		waitCount := func(n int) {
			t.Helper()
			deadline := time.Now().Add(7 * time.Second)
			for len(list()) != n {
				if time.Now().After(deadline) {
					t.Fatalf("expected %d test containers after cleanup", n)
				}
				time.Sleep(100 * time.Millisecond)
			}
		}
		waitCount(1)
		if !slices.Contains(list(), results[2].containerID) {
			t.Fatal("reclaimed active session")
		}
		results[2].runner.close(fmt.Errorf("isolated test disconnect"))
		waitCount(0)
		if results[2].snapshot()["state"] != "error" {
			t.Fatal("disconnect did not terminate adapter")
		}
	}
}
