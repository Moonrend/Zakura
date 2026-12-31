package rpc

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Moonrend/Zakura/apps/agent/internal/docker"
)

func TestWorkspaceRemoveLabeledContainers(t *testing.T) {
	h, b := workspaceRPCFixture(t)
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "docker.jsonl")
	t.Setenv("ZAKURA_DOCKER", bin)
	t.Setenv("ZAKURA_TEST_RECEIPT_RPC_LOG", log)
	target := b.Target
	op := docker.CreateOperation{ID: "create-acp", TenantID: target.TenantID, SpaceID: target.SpaceID, ComputerID: "computer", InstanceID: target.InstanceID, Generation: target.Generation, DiskID: target.DiskID, LocatorVersion: target.LocatorVersion, NodeIncarnation: target.NodeIncarnation, Purpose: "acp-adapter"}
	mount, err := h.workspaceState.Mount(b.Disk)
	if err != nil {
		t.Fatal(err)
	}
	request := map[string]any{"workspace": b, "operation": op, "name": "zakura-acp-1", "image": "workspace:1", "volumes": []docker.Volume{mount},
		"labels": map[string]string{"zakura.tenant": target.TenantID, "zakura.space": target.SpaceID, "zakura.computer": "computer", "zakura.purpose": "acp-adapter", "zakura.acp-instance": "PROCESS1",
			"zakura.workspace-instance": target.InstanceID, "zakura.workspace-generation": strconv.FormatInt(target.Generation, 10), "zakura.disk": target.DiskID, "zakura.disk-version": strconv.FormatInt(target.LocatorVersion, 10), "zakura.node-incarnation": target.NodeIncarnation}}
	if response := createReceiptRPCCall(t, h, "docker.create", request); response.Error != "" {
		t.Fatal(response.Error)
	}
	for _, label := range []string{"zakura.purpose=acp-adapter", "zakura.acp-instance=", "zakura.acp-instance=a b"} {
		if response := createReceiptRPCCall(t, h, "workspace.removeLabeled", map[string]any{"workspace": b, "label": label}); response.Error == "" {
			t.Fatalf("label %q accepted", label)
		}
	}
	// Another process's label selects nothing.
	response := createReceiptRPCCall(t, h, "workspace.removeLabeled", map[string]any{"workspace": b, "label": "zakura.acp-instance=OTHER"})
	if response.Error != "" || !strings.Contains(string(response.Result), `"removed":0`) {
		t.Fatalf("other process: %+v", response)
	}
	response = createReceiptRPCCall(t, h, "workspace.removeLabeled", map[string]any{"workspace": b, "label": "zakura.acp-instance=PROCESS1"})
	if response.Error != "" || !strings.Contains(string(response.Result), `"removed":1`) || !strings.Contains(string(response.Result), `"remaining":0`) {
		t.Fatalf("batch removal: %+v", response)
	}
	// The ledger effect is released: a later exact cleanup is a no-op.
	if response := createReceiptRPCCall(t, h, "docker.stop", map[string]any{"workspace": b, "id": "receipt-rpc-id", "remove": true}); response.Error != "" {
		t.Fatalf("effect not released: %+v", response)
	}
}
