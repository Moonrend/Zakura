package rpc

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sandboxCall(t *testing.T, h *Handler, method string, p any) Msg {
	t.Helper()
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var response Msg
	h.Dispatch(context.Background(), Msg{ID: "sandbox-test", Method: method, Params: raw}, func(msg Msg) { response = msg })
	return response
}

func TestSandboxRPCPolicyAndEnforcement(t *testing.T) {
	t.Setenv("ZAKURA_SANDBOX_ENABLED", "")
	h := New("computer", t.TempDir())
	for _, mode := range []string{"", "host"} {
		enabled, err := h.sandboxRequested(json.RawMessage(`{"executionMode":"` + mode + `"}`))
		if err != nil || enabled {
			t.Fatalf("legacy mode unexpectedly isolated: %v %v", enabled, err)
		}
	}
	t.Setenv("ZAKURA_SANDBOX_ENABLED", "true")
	enforced := New("computer", t.TempDir())
	t.Setenv("ZAKURA_SANDBOX_ENABLED", "")
	enabled, err := enforced.sandboxRequested(json.RawMessage(`{"executionMode":"host"}`))
	if err != nil || !enabled {
		t.Fatalf("request downgraded operator policy: %v %v", enabled, err)
	}
	result := sandboxCall(t, enforced, "sandbox.policy", map[string]any{})
	var policy struct {
		Enforced     bool   `json:"enforced"`
		Default      string `json:"defaultExecutionMode"`
		HostIsolated bool   `json:"hostModeIsolated"`
	}
	if err := json.Unmarshal(result.Result, &policy); err != nil {
		t.Fatal(err)
	}
	if !policy.Enforced || policy.Default != "sandbox" || policy.HostIsolated {
		t.Fatalf("incorrect policy disclosure: %+v", policy)
	}
}

func TestSandboxRPCRejectsUnsupportedTransports(t *testing.T) {
	t.Setenv("ZAKURA_SANDBOX_ENABLED", "")
	h := New("computer", t.TempDir())
	for _, method := range []string{"host.pty.start", "docker.create", "docker.run", "docker.start", "docker.exec", "docker.exec.start", "docker.attach", "docker.recreate"} {
		t.Run(method, func(t *testing.T) {
			result := sandboxCall(t, h, method, map[string]any{"executionMode": "sandbox", "spaceId": "space-a"})
			if result.Error == "" || !strings.Contains(result.Error, "sandbox") {
				t.Fatalf("unsupported transport was not refused: %+v", result)
			}
		})
	}
	for _, method := range []string{"host.exec", "host.exec.start", "host.exec.get", "host.exec.kill"} {
		result := sandboxCall(t, h, method, map[string]any{"executionMode": "unknown"})
		if result.Error == "" {
			t.Fatalf("%s accepted unknown execution mode", method)
		}
	}
	var response Msg
	h.Dispatch(context.Background(), Msg{ID: "invalid", Method: "host.exec", Params: json.RawMessage(`{"`)}, func(msg Msg) { response = msg })
	if response.Error == "" {
		t.Fatal("malformed policy accepted")
	}
}

func TestHostPTYRejectsSpaceScopedExecution(t *testing.T) {
	t.Setenv("ZAKURA_SANDBOX_ENABLED", "")
	h := New("computer", t.TempDir())
	result := sandboxCall(t, h, "host.pty.start", map[string]any{"spaceId": "space-a", "command": []string{os.Args[0]}})
	if result.Error == "" || !strings.Contains(result.Error, "container mode") {
		t.Fatalf("space-scoped host terminal was not refused: %+v", result)
	}
	if _, err := os.Stat(h.workspace("space-a")); !os.IsNotExist(err) {
		t.Fatalf("space-scoped host terminal created a workspace: %v", err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.ptys) != 0 {
		t.Fatalf("space-scoped host terminal allocated %d streams", len(h.ptys))
	}
}

func TestSandboxRPCRequiresWorkspaceAndAvailableBackend(t *testing.T) {
	t.Setenv("ZAKURA_SANDBOX_ENABLED", "")
	t.Setenv("ZAKURA_SANDBOX_IMAGE", "")
	h := New("computer", t.TempDir())
	for _, method := range []string{"host.exec", "host.exec.start", "host.exec.get", "host.exec.kill"} {
		result := sandboxCall(t, h, method, map[string]any{"executionMode": "sandbox", "command": []string{"printf", "hello"}})
		if result.Error == "" || !strings.Contains(result.Error, "spaceId") {
			t.Fatalf("%s accepted absent workspace: %+v", method, result)
		}
	}
	result := sandboxCall(t, h, "host.exec", map[string]any{"executionMode": "sandbox", "spaceId": "space-a", "command": []string{"printf", "hello"}})
	if result.Error == "" || !strings.Contains(result.Error, "ZAKURA_SANDBOX_IMAGE") {
		t.Fatalf("missing image did not fail closed: %+v", result)
	}
	for _, method := range []string{"host.exec.get", "host.exec.kill"} {
		result = sandboxCall(t, h, method, map[string]any{"executionMode": "sandbox", "spaceId": "space-b", "id": "unknown-job"})
		if result.Error == "" || !strings.Contains(result.Error, "not found") {
			t.Fatalf("unknown job exposed: %+v", result)
		}
	}
}

func TestSandboxRPCRejectsSymlinkWorkspaceRoot(t *testing.T) {
	t.Setenv("ZAKURA_SANDBOX_ENABLED", "")
	storage := t.TempDir()
	target := t.TempDir()
	if err := os.MkdirAll(filepath.Join(storage, "spaces", "space-a"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(storage, "spaces", "space-a", "workspace")); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	h := New("computer", storage)
	if _, err := h.sandboxRoot("space-a"); err == nil {
		t.Fatal("symlink workspace accepted")
	}
}

func TestDockerCreateRejectsMalformedConfiguration(t *testing.T) {
	t.Setenv("ZAKURA_SANDBOX_ENABLED", "")
	h := New("server", t.TempDir())
	for _, raw := range []string{`{"name":"test","image":"workspace:1","unknown":true}`, `{"name":"test","image":"workspace:1"} {}`, `null`, `[]`, `{`, `{"image":"workspace:1"}`} {
		var response Msg
		h.Dispatch(context.Background(), Msg{ID: "create-invalid", Method: "docker.create", Params: json.RawMessage(raw)}, func(msg Msg) { response = msg })
		if response.Error == "" {
			t.Fatalf("invalid configuration accepted: %s", raw)
		}
	}
}

func TestHardenedRootSpaceIDAndSandboxMethodGuards(t *testing.T) {
	t.Setenv("ZAKURA_SANDBOX_ENABLED", "")
	serverHandler := New("server", t.TempDir())
	res := sandboxCall(t, serverHandler, "host.fs.list", map[string]any{"root": "/etc", "path": "/"})
	if res.Error == "" {
		t.Fatal("server handler accepted caller-supplied root")
	}
	for _, badSpace := range []string{"..", "../etc", "a/b", `a\b`} {
		res = sandboxCall(t, serverHandler, "host.fs.list", map[string]any{"spaceId": badSpace, "path": "/"})
		if res.Error == "" {
			t.Fatalf("accepted invalid spaceId %q", badSpace)
		}
	}
	t.Setenv("ZAKURA_SANDBOX_ENABLED", "true")
	enforced := New("computer", t.TempDir())
	for _, method := range []string{"docker.copy", "sys.update"} {
		res = sandboxCall(t, enforced, method, map[string]any{})
		if res.Error == "" || !strings.Contains(res.Error, "sandbox") {
			t.Fatalf("%s was not denied in sandbox mode: %+v", method, res)
		}
	}
	res = sandboxCall(t, enforced, "host.fs.list", map[string]any{"root": "/etc", "path": "/"})
	if res.Error == "" {
		t.Fatal("sandbox handler accepted caller-supplied root")
	}
}

func TestSysInfoWorkspaceProtocolV2WithoutDocker(t *testing.T) {
	storage := t.TempDir()
	t.Setenv("ZAKURA_SANDBOX_ENABLED", "")
	t.Setenv("ZAKURA_AGENT_STATE_DIR", "")
	t.Setenv("ZAKURA_WORKSPACE_VOLUME", "")
	t.Setenv("ZAKURA_DOCKER", filepath.Join(storage, "missing-docker"))

	for _, kind := range []string{"server", "computer"} {
		h := New(kind, storage)
		res := sandboxCall(t, h, "sys.info", map[string]any{})
		if res.Error != "" {
			t.Fatalf("sys.info(%s) failed: %s", kind, res.Error)
		}
		var info struct {
			Docker struct {
				OK bool `json:"ok"`
			} `json:"docker"`
			Capabilities map[string]bool `json:"capabilities"`
		}
		if err := json.Unmarshal(res.Result, &info); err != nil {
			t.Fatal(err)
		}
		if info.Docker.OK {
			t.Fatalf("expected docker unavailable in test")
		}
		if !info.Capabilities["workspaceProtocolV2"] {
			t.Fatalf("expected workspaceProtocolV2=true for standalone %s node without docker: %+v", kind, info.Capabilities)
		}
	}

	// Compose container nodes backed by a named Docker volume still require Docker verification.
	t.Setenv("ZAKURA_WORKSPACE_VOLUME", "zakura_node_data")
	volumeBacked := New("server", storage)
	res := sandboxCall(t, volumeBacked, "sys.info", map[string]any{})
	if res.Error != "" {
		t.Fatalf("sys.info(volume-backed) failed: %s", res.Error)
	}
	var volumeInfo struct {
		Capabilities map[string]bool `json:"capabilities"`
	}
	if err := json.Unmarshal(res.Result, &volumeInfo); err != nil {
		t.Fatal(err)
	}
	if volumeInfo.Capabilities["workspaceProtocolV2"] {
		t.Fatalf("volume-backed node advertised workspaceProtocolV2 without docker: %+v", volumeInfo.Capabilities)
	}
}

func TestServerHandlerAllowsScopedComputerRootsAndRejectsEscapes(t *testing.T) {
	t.Setenv("ZAKURA_SANDBOX_ENABLED", "")
	storage := t.TempDir()
	outside := t.TempDir()
	serverHandler := New("server", storage)

	// 1. computerRoot pattern: mkdir under StorageRoot.
	mkdirRes := sandboxCall(t, serverHandler, "host.fs.mkdir", map[string]any{
		"root": storage,
		"path": "computers/rt-1/workspace",
	})
	if mkdirRes.Error != "" {
		t.Fatalf("expected storageRoot-scoped mkdir to succeed, got error: %s", mkdirRes.Error)
	}
	var created struct {
		Abs string `json:"abs"`
	}
	if err := json.Unmarshal(mkdirRes.Result, &created); err != nil {
		t.Fatal(err)
	}
	if created.Abs == "" {
		t.Fatal("expected non-empty abs workspace path")
	}

	// 2. remoteWorkspace pattern: read/write under <storageRoot>/computers/<id>/workspace.
	writeRes := sandboxCall(t, serverHandler, "host.fs.write", map[string]any{
		"root":    created.Abs,
		"path":    "/hello.txt",
		"content": "ok",
	})
	if writeRes.Error != "" {
		t.Fatalf("expected computer workspace write to succeed, got error: %s", writeRes.Error)
	}
	readRes := sandboxCall(t, serverHandler, "host.fs.read", map[string]any{
		"root": created.Abs,
		"path": "/hello.txt",
	})
	if readRes.Error != "" {
		t.Fatalf("expected computer workspace read to succeed, got error: %s", readRes.Error)
	}

	// 3. Reject escapes: outside dir, traversal, .zakura-workspace metadata dir, and symlinks.
	for _, badRoot := range []string{
		outside,
		filepath.Join(storage, "..", filepath.Base(outside)),
		filepath.Join(storage, ".zakura-workspace"),
		filepath.Join(storage, ".zakura-workspace", "disks"),
	} {
		res := sandboxCall(t, serverHandler, "host.fs.list", map[string]any{"root": badRoot, "path": "/"})
		if res.Error == "" {
			t.Fatalf("server handler accepted disallowed root %q", badRoot)
		}
	}

	linkPath := filepath.Join(storage, "computers", "escape-link")
	if err := os.Symlink(outside, linkPath); err == nil {
		res := sandboxCall(t, serverHandler, "host.fs.list", map[string]any{"root": filepath.Join(linkPath, "workspace"), "path": "/"})
		if res.Error == "" {
			t.Fatal("server handler accepted symlink-escaped root")
		}
	}
}
