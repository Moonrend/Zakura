package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	protocol "github.com/Moonrend/Zakura/apps/agent/workspace"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/workspaces"
	"github.com/go-chi/chi/v5"
)

func TestWorkspaceInstanceHTTPConfigureStartRetireRebuild(t *testing.T) {
	t.Run("lost-allocation", func(t *testing.T) { testInstanceRebuild(t, errWorkspaceAllocationUnconfirmed) })
	t.Run("executor-changed", func(t *testing.T) { testInstanceRebuild(t, errWorkspaceExecutorChanged) })
}

func testInstanceRebuild(t *testing.T, blockedBy error) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	ctx := context.Background()
	space, err := NewStore(d).CreateSpace(ctx, "tenant", Space{Name: "Instances"})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	containers := map[string]computerContainer{}
	receipts := map[string]computerContainer{}
	imageID := "sha256:before"
	used := int64(2 << 30)
	updates := 0
	creates := 0
	loseAttach := true
	removed := map[string]string{}
	cleanupCalls := 0
	refuseRemoval := false
	h := builtinToolHarness(t, d, "rnr_instance_lifecycle", func(method string, p map[string]any) (any, error) {
		mu.Lock()
		defer mu.Unlock()
		binding := func() (protocol.Binding, error) {
			var b protocol.Binding
			raw, _ := json.Marshal(p["workspace"])
			if err := json.Unmarshal(raw, &b); err != nil {
				return b, err
			}
			return b, b.Validate()
		}
		switch method {
		case "sys.info":
			return map[string]any{"kind": "server", "streamOwner": "new-owner", "storageRoot": "/workspace-data", "capabilities": map[string]any{"workspaceProtocolV2": true, "dockerCreateReceipts": true}}, nil
		case "workspace.identity":
			return map[string]any{"version": 1, "incarnation": "incarnation"}, nil
		case "workspace.disk.allocate":
			return map[string]any{"disk": p, "usedBytes": 0}, nil
		case "workspace.disk.usage":
			return map[string]any{"disk": p, "usedBytes": used}, nil
		case "workspace.resources.validate":
			return p, nil
		case "docker.resources":
			b, err := binding()
			if err != nil || containers[b.Target.InstanceID].DockerID != p["id"] {
				return nil, errors.New("wrong resize target")
			}
			updates++
			return p, nil
		case "workspace.attach":
			if loseAttach {
				loseAttach = false
				return nil, errors.New("lost attach reply")
			}
			return map[string]any{"target": p["target"], "ok": true}, nil
		case "workspace.mount":
			disk := p["disk"].(map[string]any)
			return map[string]any{"target": p["target"], "mount": map[string]any{"volumeName": "test-workspace-data", "volumeSubpath": "disks/" + fmt.Sprint(disk["diskId"]) + "/workspace", "containerPath": "/workspace", "noCopy": true}}, nil
		case "docker.list":
			id := strings.TrimPrefix(fmt.Sprint(p["label"]), "zakura.workspace-instance=")
			if id == fmt.Sprint(p["label"]) {
				return nil, errors.New("unscoped container observation")
			}
			if c, ok := containers[id]; ok {
				return []computerContainer{c}, nil
			}
			return []computerContainer{}, nil
		case "docker.images":
			return []computerImageStatus{{Image: serverComputerImage, ID: imageID}}, nil
		case "docker.pull":
			return map[string]any{}, nil
		case "docker.create":
			b, err := binding()
			if err != nil {
				return nil, err
			}
			v := p["volumes"].([]any)[0].(map[string]any)
			if v["volumeName"] != "test-workspace-data" || v["volumeSubpath"] != b.Disk.Locator.RelativePath || v["noCopy"] != true || v["hostPath"] != nil {
				return nil, errors.New("incorrect volume descriptor")
			}
			op := p["operation"].(map[string]any)
			if op["instanceId"] != b.Target.InstanceID || op["diskId"] != b.Target.DiskID || op["generation"] != float64(b.Target.Generation) {
				return nil, errors.New("unbound create operation")
			}
			creates++
			if creates >= 2 {
				limits, ok := p["resources"].(map[string]any)
				if !ok || limits["storageGiB"] != float64(map[int]int{2: 5, 3: 10, 4: 10}[creates]) {
					return nil, fmt.Errorf("wrong creation limits: %v", limits)
				}
			}
			c := workspaceReceiptFixture(p, fmt.Sprintf("docker-%d", creates))
			c.ImageID = imageID
			receipts[c.Labels["zakura.create-operation"]] = c
			containers[b.Target.InstanceID] = c
			return c, nil
		case "docker.create.status":
			c, ok := receipts[fmt.Sprint(p["operationId"])]
			if !ok || p["operationId"] != c.Labels["zakura.create-operation"] {
				return nil, errors.New("receipt identity changed")
			}
			return workspaceReceiptStatusFixture(c), nil
		case "docker.inspect":
			for _, c := range containers {
				if c.DockerID == p["id"] {
					return c, nil
				}
			}
			return nil, fmt.Errorf("docker inspect: Error: No such object: %s: container absent", p["id"])
		case "docker.stop", "docker.start":
			b, err := binding()
			if err != nil {
				return nil, err
			}
			c := containers[b.Target.InstanceID]
			if method == "docker.stop" && p["remove"] == true && removed[b.Target.InstanceID] == p["id"] {
				cleanupCalls++
				return map[string]any{"ok": true}, nil
			}
			if method == "docker.stop" && p["remove"] == true && p["id"] == c.DockerID && c.Status == "exited" {
				cleanupCalls++
				if refuseRemoval {
					return nil, errors.New("removal refused")
				}
				removed[b.Target.InstanceID] = c.DockerID
				delete(containers, b.Target.InstanceID)
				if cleanupCalls == 1 {
					return nil, errors.New("lost removal reply")
				}
				return map[string]any{"ok": true}, nil
			}
			if p["id"] != c.DockerID || p["remove"] == true {
				return nil, errors.New("wrong lifecycle target")
			}
			c.Status = "running"
			if method == "docker.stop" {
				c.Status = "exited"
			}
			containers[b.Target.InstanceID] = c
			return c, nil
		default:
			return nil, fmt.Errorf("unexpected RPC %s", method)
		}
	})
	if _, err := d.DB.Exec(`UPDATE runtime_nodes SET incarnation='incarnation' WHERE id='node'`); err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	h.registerComputers(router)
	h.registerWorkspaceDisks(router)
	base := "/spaces/" + space.ID
	call := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, base+path, strings.NewReader(body))
		r = r.WithContext(httpx.WithPrincipal(r.Context(), httpx.Principal{TenantID: "tenant", Role: "owner"}))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	allocate := func() string {
		t.Helper()
		w := call(http.MethodPost, "/disks", `{"name":"Data","nodeId":"node"}`)
		if w.Code != 201 {
			t.Fatalf("allocate: %d %s", w.Code, w.Body)
		}
		var response struct {
			Disk workspaces.Disk `json:"disk"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		return response.Disk.ID
	}
	firstDisk := allocate()
	configuration := fmt.Sprintf(`{"diskId":%q,"workspaceImage":%q,"enableComputer":false}`, firstDisk, serverComputerImage)
	if w := call(http.MethodPut, "/computer/config", configuration); w.Code != 502 {
		t.Fatalf("lost attach: %d %s", w.Code, w.Body)
	}
	first, err := h.workspaceStore().Current(ctx, "tenant", space.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.DB.Exec(`UPDATE computer_workspace_leases SET expires_at=0 WHERE space_id=?`, space.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.recoverSpaceWorkspaces(ctx, 10); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"start", "stop", "start"} {
		if w := call(http.MethodPost, "/computer/"+action, `{}`); w.Code != 200 {
			t.Fatalf("%s: %d %s", action, w.Code, w.Body)
		}
	}
	if w := call(http.MethodDelete, "/computer", fmt.Sprintf(`{"expectedInstanceId":%q,"requestId":"delete-first"}`, first.InstanceID)); w.Code != 202 {
		t.Fatalf("retire: %d %s", w.Code, w.Body)
	}
	if w := call(http.MethodPut, "/computer/config", configuration); w.Code != 409 {
		t.Fatalf("reused unreleased disk: %d %s", w.Code, w.Body)
	}
	secondDisk := allocate()
	if w := call(http.MethodPut, "/computer/config", fmt.Sprintf(`{"diskId":%q,"resources":{"cpuMillis":1000,"memoryMiB":2048,"storageGiB":5}}`, secondDisk)); w.Code != 200 {
		t.Fatalf("rebuild config: %d %s", w.Code, w.Body)
	}
	if w := call(http.MethodPost, "/computer/start", `{}`); w.Code != 200 {
		t.Fatalf("rebuild start: %d %s", w.Code, w.Body)
	}
	second, err := h.workspaceStore().Current(ctx, "tenant", space.ID)
	if err != nil || second.InstanceID == first.InstanceID || second.Generation <= first.Generation || second.DiskID != secondDisk {
		t.Fatalf("replacement: %+v %v", second, err)
	}
	resize := func(instance string, storage, status int) {
		t.Helper()
		w := call(http.MethodPut, "/computer/resources", fmt.Sprintf(`{"expectedInstanceId":%q,"resources":{"cpuMillis":1500,"memoryMiB":3072,"storageGiB":%d}}`, instance, storage))
		if w.Code != status {
			t.Fatalf("resize: %d %s", w.Code, w.Body)
		}
	}
	resize(first.InstanceID, 5, 409)
	resize(second.InstanceID, 1, 409)
	if _, err = d.DB.Exec(`UPDATE runtime_nodes SET is_shared=TRUE WHERE id='node'`); err != nil {
		t.Fatal(err)
	}
	resize(second.InstanceID, 0, 409)
	resize(second.InstanceID, 100, 409)
	if _, err = d.DB.Exec(`UPDATE runtime_nodes SET is_shared=FALSE WHERE id='node'`); err != nil {
		t.Fatal(err)
	}
	resize(second.InstanceID, 20, 200)
	resize(second.InstanceID, 10, 200)
	mu.Lock()
	used = 11 << 30
	mu.Unlock()
	h.sampleWorkspaceStorage(ctx)
	stopped, err := h.store.GetSpace(ctx, "tenant", space.ID)
	if err != nil || stopped.WorkspaceStatus != "stopped" {
		t.Fatalf("storage monitor failed to stop workspace: %s %v", stopped.WorkspaceStatus, err)
	}
	if w := call(http.MethodPost, "/computer/start", `{}`); w.Code == 200 || !strings.Contains(w.Body.String(), "数据盘用量超过限制") {
		t.Fatalf("over quota start: %d %s", w.Code, w.Body)
	}
	resize(second.InstanceID, 20, 200)
	if w := call(http.MethodPost, "/computer/start", `{}`); w.Code != 200 {
		t.Fatalf("expanded start: %d %s", w.Code, w.Body)
	}
	mu.Lock()
	used = 2 << 30
	mu.Unlock()
	resize(second.InstanceID, 10, 200)
	var count int
	if err := d.DB.QueryRow(`SELECT COUNT(*) FROM workspace_create_operations WHERE space_id=? AND identity_version=2`, space.ID).Scan(&count); err != nil || count != 2 {
		t.Fatalf("creation intents lost: %d %v", count, err)
	}
	if err := d.DB.QueryRow(`SELECT COUNT(*) FROM managed_containers WHERE space_id=? AND workspace_instance_id=? AND docker_id='docker-1'`, space.ID, first.InstanceID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("old metadata overwritten: %d %v", count, err)
	}
	mu.Lock()
	if creates != 2 || len(containers) != 2 || updates != 4 {
		mu.Unlock()
		t.Fatalf("old container interfered: %d %d", creates, len(containers))
	}
	imageID = "sha256:after"
	mu.Unlock()
	runner, err := h.hub.get("node")
	if err != nil {
		t.Fatal(err)
	}
	_, targets, err := h.workspaceImagePlan(ctx, "tenant", runner, serverComputerImage, false)
	if err != nil || len(targets) != 1 || targets[0].container.DockerID != "docker-2" {
		t.Fatalf("plan: %+v %v", targets, err)
	}
	busy, err := h.acquireSpaceSharedLease(ctx, "tenant", space.ID, "terminal")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.upgradeWorkspace(ctx, runner, targets[0]); err == nil {
		t.Fatal("replaced busy workspace")
	}
	busy.release()
	// Reproduce a retained starting lease after a pre-stop failure.
	streamID, closeMethod := "old-stream", "docker.exec.close"
	for _, row := range []workspaceConnection{
		{ID: "active-terminal", Kind: "terminal", State: "active", WorkspaceInstanceID: &second.InstanceID, StreamID: &streamID, CloseMethod: &closeMethod},
		{ID: "missing-terminal", Kind: "terminal", State: "unknown", WorkspaceInstanceID: &second.InstanceID},
		{ID: "missing-desktop", Kind: "desktop", State: "allocating", WorkspaceInstanceID: &second.InstanceID},
		{ID: "retired-terminal", Kind: "terminal", State: "unknown", WorkspaceInstanceID: &first.InstanceID},
		{ID: "attached-computer", Kind: "computer_terminal", State: "unknown"},
	} {
		if row.StreamID != nil && blockedBy == errWorkspaceAllocationUnconfirmed {
			continue
		}
		row.SpaceID, row.TenantID, row.NodeID, row.StreamOwner = space.ID, "tenant", "node", "old-owner"
		if err := d.Gorm.Table("workspace_connections").Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	previous, err := h.acquireSpaceWorkspace(ctx, "tenant", space.ID, "starting", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.stopSpaceWorkspaceWithLease(ctx, previous); err == nil || err.Error() != blockedBy.Error() {
		t.Fatalf("failed to reproduce blocked upgrade: %v", err)
	}
	if err := h.startSpaceWorkspace(ctx, targets[0].space); !errors.Is(err, errWorkspaceStarting) {
		t.Fatalf("ordinary start bypassed recovery: %v", err)
	}
	_, targets, err = h.workspaceImagePlan(ctx, "tenant", runner, serverComputerImage, false)
	if err != nil || len(targets) != 1 || targets[0].space.WorkspaceStatus != "error" {
		t.Fatalf("retry plan: %+v %v", targets, err)
	}
	updated, err := h.upgradeWorkspace(ctx, runner, targets[0])
	if err != nil || updated.DockerID != "docker-3" || updated.Labels["zakura.disk"] != secondDisk || updated.Labels["zakura.workspace-instance"] != second.InstanceID {
		t.Fatalf("upgrade: %+v %v", updated, err)
	}
	if err := previous.check(ctx); !errors.Is(err, errWorkspaceLeaseLost) {
		t.Fatalf("previous lease survived retry: %v", err)
	}
	var remaining []string
	if err := d.Gorm.Table("workspace_connections").Order("id").Pluck("id", &remaining).Error; err != nil || strings.Join(remaining, ",") != "attached-computer,retired-terminal" {
		t.Fatalf("remaining connections: %v %v", remaining, err)
	}
	recovered, err := h.store.GetSpace(ctx, "tenant", space.ID)
	if err != nil || recovered.WorkspaceStatus != "running" || recovered.LastError != nil {
		t.Fatalf("upgrade did not clear failure: %+v %v", recovered, err)
	}
	if _, err = h.upgradeWorkspace(ctx, runner, targets[0]); err == nil {
		t.Fatal("stale plan accepted")
	}
	_, targets, err = h.workspaceImagePlan(ctx, "tenant", runner, serverComputerImage, false)
	if err != nil || len(targets) != 0 {
		t.Fatalf("unexpected pending update: %+v %v", targets, err)
	}
	if w := call(http.MethodPost, "/computer/stop", `{}`); w.Code != 200 {
		t.Fatalf("stop: %d %s", w.Code, w.Body)
	}
	mu.Lock()
	imageID = "sha256:newer"
	mu.Unlock()
	entries, targets, err := h.workspaceImagePlan(ctx, "tenant", runner, serverComputerImage, false)
	if err != nil || len(targets) != 1 || entries[0]["runningStale"] != false || entries[0]["updateAvailable"] != true {
		t.Fatalf("stopped plan: %+v %v", entries, err)
	}
	if item, err := h.upgradeWorkspace(ctx, runner, targets[0]); err != nil || item.DockerID != "" {
		t.Fatalf("stopped cleanup: %+v %v", item, err)
	}
	final, err := h.store.GetSpace(ctx, "tenant", space.ID)
	if err != nil || final.WorkspaceStatus != "stopped" || !sameWorkspaceInstance(final, recovered) {
		t.Fatalf("stopped workspace changed: %+v %v", final, err)
	}
	if err := d.DB.QueryRow(`SELECT COUNT(*) FROM workspace_create_operations WHERE space_id=? AND workspace_instance_id=?`, space.ID, second.InstanceID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("stale creation intent: %d %v", count, err)
	}
	mu.Lock()
	if creates != 3 || cleanupCalls != 3 || len(containers) != 1 || containers[first.InstanceID].DockerID != "docker-1" || removed[second.InstanceID] != "docker-3" {
		mu.Unlock()
		t.Fatal("upgrade touched another instance")
	}
	mu.Unlock()
	if w := call(http.MethodPost, "/computer/start", `{}`); w.Code != 200 {
		t.Fatalf("restart after cleanup: %d %s", w.Code, w.Body)
	}
	mu.Lock()
	current := containers[second.InstanceID]
	imageID = "sha256:next"
	refuseRemoval = true
	mu.Unlock()
	if current.DockerID != "docker-4" || current.ImageID != "sha256:newer" || current.Labels["zakura.disk"] != secondDisk {
		t.Fatalf("restart lost disk or image: %+v", current)
	}
	// A failed removal must leave the original journal and container intact.
	row := workspaceConnection{ID: "pending", TenantID: "tenant", SpaceID: space.ID, NodeID: "node", StreamOwner: "owner", Kind: "desktop", State: "unknown", WorkspaceInstanceID: &second.InstanceID, StreamID: &streamID, CloseMethod: &closeMethod}
	if blockedBy == errWorkspaceAllocationUnconfirmed {
		row.StreamID, row.CloseMethod = nil, nil
	}
	if err := d.Gorm.Table("workspace_connections").Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	_, targets, err = h.workspaceImagePlan(ctx, "tenant", runner, serverComputerImage, false)
	if err != nil || len(targets) != 1 {
		t.Fatalf("next update: %+v %v", targets, err)
	}
	if _, err := h.upgradeWorkspace(ctx, runner, targets[0]); err == nil || !strings.Contains(err.Error(), "removal refused") {
		t.Fatalf("removal failure: %v", err)
	}
	if err := d.DB.QueryRow(`SELECT COUNT(*) FROM workspace_connections WHERE id='pending'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("lost unconfirmed connection: %d %v", count, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if creates != 4 || cleanupCalls != 4 || containers[second.InstanceID].DockerID != current.DockerID || containers[first.InstanceID].DockerID != "docker-1" {
		t.Fatal("recreated or retried despite failed removal")
	}
}
