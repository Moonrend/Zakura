package rpc

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Moonrend/Zakura/apps/agent/internal/docker"
	protocol "github.com/Moonrend/Zakura/apps/agent/workspace"
)

func TestWorkspaceResourceRPCDocker(t *testing.T) {
	image := os.Getenv("ZAKURA_TEST_RESOURCE_IMAGE")
	if image == "" {
		t.Skip("set ZAKURA_TEST_RESOURCE_IMAGE for Docker integration")
	}
	h, b := workspaceRPCFixture(t)
	ctx := context.Background()
	target := b.Target
	mount, err := h.workspaceState.Mount(b.Disk)
	if err != nil {
		t.Fatal(err)
	}
	spec := protocol.Resources{CPU: 500, Memory: 1024, Storage: 5}
	invoke := func(method string, params any) json.RawMessage {
		t.Helper()
		res := createReceiptRPCCall(t, h, method, params)
		if res.Error != "" {
			t.Fatalf("%s: %s", method, res.Error)
		}
		return res.Result
	}
	invoke("workspace.resources.validate", spec)
	name := "zakura-resource-test-" + strings.ToLower(target.NodeIncarnation)
	op := docker.CreateOperation{ID: "resources-test", TenantID: target.TenantID, SpaceID: target.SpaceID, ComputerID: "computer", InstanceID: target.InstanceID, Generation: target.Generation, DiskID: target.DiskID, LocatorVersion: target.LocatorVersion, NodeIncarnation: target.NodeIncarnation}
	labels := map[string]string{"zakura.tenant": target.TenantID, "zakura.space": target.SpaceID, "zakura.computer": "computer", "zakura.purpose": "workspace", "zakura.workspace-instance": target.InstanceID, "zakura.workspace-generation": "1", "zakura.disk": target.DiskID, "zakura.disk-version": "1", "zakura.node-incarnation": target.NodeIncarnation}
	create := func() docker.ContainerInfo {
		t.Helper()
		result := invoke("docker.create", map[string]any{"workspace": b, "operation": op, "name": name, "image": image, "volumes": []docker.Volume{mount}, "labels": labels, "network": "none", "resources": spec})
		var c docker.ContainerInfo
		if json.Unmarshal(result, &c) != nil || c.DockerID == "" {
			t.Fatal("missing container ID")
		}
		t.Cleanup(func() { _ = docker.CommandContext(ctx, "rm", "-f", c.DockerID).Run() })
		return c
	}
	c := create()
	check := func(want string) {
		t.Helper()
		out, err := docker.CommandContext(ctx, "inspect", "-f", "{{.HostConfig.NanoCpus}} {{.HostConfig.Memory}} {{.State.Running}}", c.DockerID).Output()
		if err != nil || strings.TrimSpace(string(out)) != want {
			t.Fatalf("%s %v", out, err)
		}
	}
	check("500000000 1073741824 true")
	spec.CPU, spec.Memory = 1000, 2048
	invoke("docker.resources", map[string]any{"id": c.DockerID, "workspace": b, "resources": spec})
	check("1000000000 2147483648 true")
	invoke("docker.stop", map[string]any{"id": c.DockerID, "workspace": b, "remove": false})
	spec.CPU, spec.Memory = 500, 1024
	invoke("docker.resources", map[string]any{"id": c.DockerID, "workspace": b, "resources": spec})
	check("500000000 1073741824 false")
	invoke("docker.start", map[string]any{"id": c.DockerID, "workspace": b})
	check("500000000 1073741824 true")
	invoke("host.fs.write", map[string]any{"workspace": b, "path": "keep.txt", "content": "saved"})
	invoke("docker.stop", map[string]any{"id": c.DockerID, "workspace": b, "remove": false})
	for range 2 {
		invoke("docker.stop", map[string]any{"id": c.DockerID, "workspace": b, "remove": true})
	}
	missing := createReceiptRPCCall(t, h, "docker.inspect", map[string]any{"id": c.DockerID})
	if !strings.Contains(strings.ToLower(missing.Error), "no such object: "+c.DockerID) && !strings.Contains(strings.ToLower(missing.Error), "no such container: "+c.DockerID) {
		t.Fatalf("old container removal not confirmed: %s", missing.Error)
	}
	op.ID = "resources-replacement"
	replacement := create()
	if replacement.DockerID == c.DockerID {
		t.Fatal("old container reused")
	}
	if data, err := docker.CommandContext(ctx, "exec", replacement.DockerID, "cat", "/workspace/keep.txt").CombinedOutput(); err != nil || string(data) != "saved" {
		t.Fatalf("data disk lost: %s %v", data, err)
	}
}

func TestWorkspaceContainerReleaseAndDiskReuse(t *testing.T) {
	for _, purpose := range []string{"", "acp-adapter", "acp-login", "component"} {
		t.Run("purpose="+purpose, func(t *testing.T) { testWorkspaceContainerRelease(t, purpose) })
	}
}

func TestPinnedStorageWrites(t *testing.T) {
	h, b := workspaceRPCFixture(t)
	for _, test := range []struct {
		path, content string
		reject        bool
	}{{"keep", "abcd", false}, {"other", "x", true}, {"keep", "abcdx", true}, {"keep", "ab", false}, {"other", "cd", false}} {
		response := createReceiptRPCCall(t, h, "host.fs.write", map[string]any{"workspace": b, "path": test.path, "content": test.content, "storageLimitBytes": 4})
		if (response.Error != "") != test.reject {
			t.Fatalf("%+v: %s", test, response.Error)
		}
	}
}

func testWorkspaceContainerRelease(t *testing.T, purpose string) {
	h, b := workspaceRPCFixture(t)
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "docker.jsonl")
	t.Setenv("ZAKURA_DOCKER", bin)
	t.Setenv("ZAKURA_TEST_RECEIPT_RPC_LOG", log)
	target := b.Target
	op := docker.CreateOperation{ID: "create-1", TenantID: target.TenantID, SpaceID: target.SpaceID, ComputerID: "computer", InstanceID: target.InstanceID, Generation: target.Generation, DiskID: target.DiskID, LocatorVersion: target.LocatorVersion, NodeIncarnation: target.NodeIncarnation}
	op.Purpose = purpose
	labelPurpose := purpose
	if labelPurpose == "" {
		labelPurpose = "workspace"
	}
	mount, err := h.workspaceState.Mount(b.Disk)
	if err != nil {
		t.Fatal(err)
	}
	request := map[string]any{"workspace": b, "operation": op, "name": "instance-workspace", "image": "workspace:1", "volumes": []docker.Volume{mount},
		"labels": map[string]string{"zakura.tenant": target.TenantID, "zakura.space": target.SpaceID, "zakura.computer": "computer", "zakura.purpose": labelPurpose,
			"zakura.workspace-instance": target.InstanceID, "zakura.workspace-generation": strconv.FormatInt(target.Generation, 10), "zakura.disk": target.DiskID, "zakura.disk-version": strconv.FormatInt(target.LocatorVersion, 10), "zakura.node-incarnation": target.NodeIncarnation}}
	if purpose == "component" {
		request["labels"].(map[string]string)["zakura.instance"] = "component-1"
		if response := createReceiptRPCCall(t, h, "docker.create", request); response.Error == "" {
			t.Fatal("component mounted entire workspace")
		}
		request["volumes"] = []docker.Volume{componentWorkspaceMount(mount, "component-1")}
	}
	for range 2 {
		response := createReceiptRPCCall(t, h, "docker.create", request)
		if response.Error != "" {
			t.Fatal(response.Error)
		}
		h = New("server", h.StorageRoot)
	}
	if response := createReceiptRPCCall(t, h, "host.fs.write", map[string]any{"workspace": b, "path": "keep", "content": "data"}); response.Error != "" {
		t.Fatal(response.Error)
	}
	for _, method := range []string{"docker.start", "docker.stop", "docker.exec", "docker.exec.start", "docker.attach"} {
		response := createReceiptRPCCall(t, h, method, map[string]any{"id": "receipt-rpc-id", "command": []string{"true"}})
		if !strings.Contains(response.Error, "pinned") {
			t.Fatalf("unbound %s: %+v", method, response)
		}
	}
	for _, id := range []string{"instance-workspace", "receipt", "other-container"} {
		limits := map[string]any{"cpuMillis": 1000, "memoryMiB": 1024, "storageGiB": 5}
		if response := createReceiptRPCCall(t, h, "docker.resources", map[string]any{"workspace": b, "id": id, "resources": limits}); response.Error == "" {
			t.Fatal("unverified resize accepted")
		}
		response := createReceiptRPCCall(t, h, "docker.exec", map[string]any{"workspace": b, "id": id, "command": []string{"true"}})
		if response.Error == "" {
			t.Fatal("non-exact container accepted")
		}
	}
	response := createReceiptRPCCall(t, h, "docker.exec", map[string]any{"workspace": b, "id": "receipt-rpc-id", "command": []string{"true"}, "timeoutMs": 10000})
	if response.Error != "" || !strings.Contains(string(response.Result), "pinned-execution") {
		t.Fatalf("pinned execution: %+v", response)
	}
	if purpose != "" {
		for range 2 {
			response := createReceiptRPCCall(t, h, "docker.stop", map[string]any{"workspace": b, "id": "receipt-rpc-id", "remove": true})
			if response.Error != "" {
				t.Fatalf("sidecar cleanup: %+v", response)
			}
			h = New("server", h.StorageRoot)
		}
		if response := createReceiptRPCCall(t, h, "host.fs.write", map[string]any{"workspace": b, "path": "still-attached", "content": "yes"}); response.Error != "" {
			t.Fatalf("sidecar cleanup revoked workspace: %+v", response)
		}
		if response := createReceiptRPCCall(t, h, "docker.create", request); response.Error == "" {
			t.Fatal("released sidecar operation restarted")
		}
	}
	for range 2 {
		response := createReceiptRPCCall(t, h, "workspace.release", b)
		if response.Error != "" || !strings.Contains(string(response.Result), `"released":true`) {
			t.Fatalf("release: %+v", response)
		}
	}
	if response := createReceiptRPCCall(t, h, "docker.create", request); !strings.Contains(response.Error, "revoked") {
		t.Fatalf("late create: %+v", response)
	}
	delete(request, "workspace")
	if response := createReceiptRPCCall(t, h, "docker.create", request); !strings.Contains(response.Error, "pinned") {
		t.Fatalf("unfenced create: %+v", response)
	}
	b.Target.InstanceID, b.Target.Generation = "replacement", 2
	if response := createReceiptRPCCall(t, h, "workspace.attach", b); response.Error != "" {
		t.Fatal(response.Error)
	}
	response = createReceiptRPCCall(t, h, "host.fs.read", map[string]any{"workspace": b, "path": "keep"})
	if response.Error != "" || !strings.Contains(string(response.Result), `"content":"data"`) {
		t.Fatalf("retained file: %+v", response)
	}
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	runs, removes := 0, 0
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var args []string
		if err := json.Unmarshal([]byte(line), &args); err != nil {
			t.Fatal(err)
		}
		if args[0] == "run" {
			runs++
		}
		if args[0] == "rm" {
			removes++
		}
	}
	if runs != 1 || removes != 1 {
		t.Fatalf("unexpected repeated effects: run=%d rm=%d", runs, removes)
	}
}
