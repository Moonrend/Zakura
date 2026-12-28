package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Moonrend/Zakura/apps/server/internal/computers"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/workspaces"
	"github.com/go-chi/chi/v5"
)

func TestWorkspaceDiskPinsUnpinnedNodeAndRefreshesCapabilities(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	space, err := NewStore(d).CreateSpace(context.Background(), "tenant", Space{Name: "DynamicNode"})
	if err != nil {
		t.Fatal(err)
	}

	var workspaceV2, dockerOK atomic.Bool
	h := builtinToolHarness(t, d, "rnr_dynamic", func(method string, params map[string]any) (any, error) {
		switch method {
		case "sys.info":
			return map[string]any{
				"version":     "test-v2",
				"kind":        "server",
				"storageRoot": "/workspace-data",
				"capabilities": map[string]any{
					"host":                true,
					"docker":              dockerOK.Load(),
					"workspaceProtocolV2": workspaceV2.Load(),
				},
			}, nil
		case "workspace.identity":
			return map[string]any{"version": 1, "incarnation": "incarnation-late"}, nil
		case "workspace.revoke":
			return map[string]any{"ok": true}, nil
		case "workspace.disk.allocate":
			return map[string]any{"disk": params, "usedBytes": 0}, nil
		default:
			return nil, fmt.Errorf("unexpected RPC %s", method)
		}
	})

	// Initial handshake happened before workspaceProtocolV2 or Docker was ready, so incarnation is empty.
	var incarnation, caps string
	if err := d.DB.QueryRow(`SELECT incarnation, capabilities_json FROM runtime_nodes WHERE id='node'`).Scan(&incarnation, &caps); err != nil {
		t.Fatal(err)
	}
	if incarnation != "" {
		t.Fatalf("expected empty initial incarnation, got %q", incarnation)
	}

	// Enable workspaceProtocolV2 without Docker; disk creation must pin incarnation on demand and succeed.
	workspaceV2.Store(true)
	router := chi.NewRouter()
	h.registerWorkspaceDisks(router)
	router.Get("/runtime-nodes/{id}/detail", h.runtimeNodeDetail)

	owner := httpx.Principal{TenantID: "tenant", Role: "owner"}
	call := func(method, urlPath, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, urlPath, strings.NewReader(body))
		req = req.WithContext(httpx.WithPrincipal(req.Context(), owner))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	w := call(http.MethodPost, "/spaces/"+space.ID+"/disks", `{"name":"HostDisk","nodeId":"node"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create disk failed: %d %s", w.Code, w.Body.String())
	}
	var created struct {
		Disk workspaces.Disk `json:"disk"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Disk.State != "available" || created.Disk.NodeIncarnation != "incarnation-late" {
		t.Fatalf("unexpected created disk: %+v", created.Disk)
	}

	if err := d.DB.QueryRow(`SELECT incarnation FROM runtime_nodes WHERE id='node'`).Scan(&incarnation); err != nil || incarnation != "incarnation-late" {
		t.Fatalf("expected pinned incarnation 'incarnation-late', got %q (err=%v)", incarnation, err)
	}

	// A periodic refresh observes Docker starting without an agent restart.
	dockerOK.Store(true)
	runner, err := h.hub.get("node")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.refreshRunnerSession(t.Context(), runner); err != nil {
		t.Fatal(err)
	}
	w = call(http.MethodGet, "/runtime-nodes/node/detail", "")
	if w.Code != http.StatusOK {
		t.Fatalf("node detail failed: %d %s", w.Code, w.Body.String())
	}
	if err := d.DB.QueryRow(`SELECT incarnation, capabilities_json FROM runtime_nodes WHERE id='node'`).Scan(&incarnation, &caps); err != nil {
		t.Fatal(err)
	}
	var detail struct {
		Node struct{ Capabilities map[string]bool }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &detail); err != nil || !detail.Node.Capabilities["docker"] || !detail.Node.Capabilities["workspaceProtocolV2"] {
		t.Fatalf("missing live capabilities: %s", w.Body.String())
	}
	if incarnation != "incarnation-late" || strings.Contains(caps, `"docker"`) || strings.Contains(caps, `"workspaceProtocolV2"`) {
		t.Fatalf("expected only a durable identity and stable capabilities, got incarnation=%q caps=%s", incarnation, caps)
	}
}

func TestRemoteAgentComputerLifecycleExecFilesAndPTY(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	ctx := context.Background()
	store := NewStore(d)
	space, err := store.CreateSpace(ctx, "tenant", Space{Name: "RemoteAgentSpace"})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := store.CreateAgent(ctx, "tenant", Agent{Name: "Coder", SpaceID: space.ID})
	if err != nil {
		t.Fatal(err)
	}
	session, err := store.CreateSession(ctx, "tenant", "", agent.ID, Session{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.DB.Exec(`INSERT INTO cloud_agent_runs(id,session_id,status,cancel_requested,created_at) VALUES('run-1',?,'running',0,'2026-10-07T00:00:00Z')`, session.ID); err != nil {
		t.Fatal(err)
	}

	var failFirstMkdir atomic.Bool
	failFirstMkdir.Store(true)

	var mu sync.Mutex
	files := map[string]string{}
	var lastExec map[string]any
	var lastPTYStart map[string]any
	var ptyClosedWithOwner string

	h := builtinToolHarness(t, d, "rnr_remote_agent", func(method string, params map[string]any) (any, error) {
		switch method {
		case "sys.info":
			return map[string]any{
				"version":     "test",
				"kind":        "server",
				"streamOwner": "owner-remote-1",
				"storageRoot": "/srv/zakura",
				"capabilities": map[string]any{
					"host":                true,
					"docker":              false,
					"pty":                 true,
					"workspaceProtocolV2": true,
				},
			}, nil
		case "workspace.identity":
			return map[string]any{"version": 1, "incarnation": "node-inc-1"}, nil
		case "workspace.revoke":
			return map[string]any{"ok": true}, nil
		case "sandbox.policy":
			return map[string]any{"enforced": false, "defaultExecutionMode": "host", "hostModeIsolated": false}, nil
		case "host.fs.mkdir":
			if failFirstMkdir.Swap(false) {
				return nil, fmt.Errorf("transient rpc failure")
			}
			root, _ := params["root"].(string)
			rel, _ := params["path"].(string)
			abs := path.Join(root, rel)
			return map[string]any{"ok": true, "path": "/" + strings.TrimPrefix(rel, "/"), "abs": abs}, nil
		case "host.fs.write":
			root, _ := params["root"].(string)
			rel, _ := params["path"].(string)
			var content string
			if b64, ok := params["base64"].(string); ok && b64 != "" {
				raw, _ := base64.StdEncoding.DecodeString(b64)
				content = string(raw)
			} else {
				content, _ = params["content"].(string)
			}
			mu.Lock()
			files[root+"::"+rel] = content
			mu.Unlock()
			return map[string]any{"ok": true, "path": rel, "revision": "rev1"}, nil
		case "host.fs.read":
			root, _ := params["root"].(string)
			rel, _ := params["path"].(string)
			mu.Lock()
			content, ok := files[root+"::"+rel]
			mu.Unlock()
			if !ok {
				return nil, fmt.Errorf("not found")
			}
			return map[string]any{"path": rel, "content": content, "base64": base64.StdEncoding.EncodeToString([]byte(content)), "size": len(content)}, nil
		case "host.exec":
			mu.Lock()
			lastExec = params
			mu.Unlock()
			return map[string]any{"exitCode": 0, "stdout": "hello from host\n", "stderr": "", "executionMode": "host", "isolated": false}, nil
		case "host.pty.start":
			mu.Lock()
			lastPTYStart = params
			mu.Unlock()
			return map[string]any{"id": "host-pty-1", "mode": "pty", "executionMode": "host", "isolated": false}, nil
		case "host.pty.write", "host.pty.resize":
			return map[string]any{"ok": true}, nil
		case "host.pty.close":
			mu.Lock()
			ptyClosedWithOwner, _ = params["streamOwner"].(string)
			mu.Unlock()
			return map[string]any{"ok": true}, nil
		default:
			return nil, fmt.Errorf("unexpected RPC %s", method)
		}
	})

	// Make node kind='server' without Docker to reproduce hk1's standalone mac/sjy nodes.
	if _, err := d.DB.Exec(`UPDATE runtime_nodes SET kind='server' WHERE id='node'`); err != nil {
		t.Fatal(err)
	}

	router := chi.NewRouter()
	h.registerComputers(router)
	owner := httpx.Principal{TenantID: "tenant", Role: "owner", UserID: "user-1"}
	call := func(method, urlPath, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, urlPath, strings.NewReader(body))
		req = req.WithContext(httpx.WithPrincipal(req.Context(), owner))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	// 1. Create remote_agent computer card on Docker-less kind='server' node.
	w := call(http.MethodPost, "/spaces/"+space.ID+"/computers", `{"name":"Mac Host","provider":"remote_agent","runtimeNodeId":"node"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create remote_agent computer failed: %d %s", w.Code, w.Body.String())
	}
	var comp computers.Computer
	if err := json.Unmarshal(w.Body.Bytes(), &comp); err != nil {
		t.Fatal(err)
	}

	// 2. Reserve runtime -> pending_approval.
	w = call(http.MethodPost, "/spaces/"+space.ID+"/computers/"+comp.ID+"/runtimes", `{}`)
	if w.Code != http.StatusOK {
		t.Fatalf("reserve runtime failed: %d %s", w.Code, w.Body.String())
	}
	var reserved computerRuntimeResponse
	if err := json.Unmarshal(w.Body.Bytes(), &reserved); err != nil {
		t.Fatal(err)
	}
	if reserved.State != computers.PendingApproval {
		t.Fatalf("expected pending_approval, got %+v", reserved)
	}

	// 3. First approve hits simulated transient RPC failure -> 409 Unknown; Reconcile recovers to Ready!
	approveBody := fmt.Sprintf(`{"incarnation":%q,"createOperationId":%q,"confirm":true}`, reserved.Incarnation, reserved.CreateOperationID)
	w = call(http.MethodPost, "/spaces/"+space.ID+"/computers/"+comp.ID+"/runtimes/"+reserved.RuntimeID+"/approve", approveBody)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected uncertain 409 on transient mkdir failure, got %d %s", w.Code, w.Body.String())
	}
	reconcileBody := fmt.Sprintf(`{"incarnation":%q,"createOperationId":%q}`, reserved.Incarnation, reserved.CreateOperationID)
	w = call(http.MethodPost, "/spaces/"+space.ID+"/computers/"+comp.ID+"/runtimes/"+reserved.RuntimeID+"/reconcile", reconcileBody)
	if w.Code != http.StatusOK {
		t.Fatalf("reconcile failed: %d %s", w.Code, w.Body.String())
	}
	var ready computerRuntimeResponse
	if err := json.Unmarshal(w.Body.Bytes(), &ready); err != nil {
		t.Fatal(err)
	}
	if ready.State != computers.Ready || !ready.ExecutionAvailable {
		t.Fatalf("expected ready runtime with execution available, got %+v", ready)
	}

	// 4. Resolve execution target for a chat run pinned to this remote_agent computer.
	if _, err := d.DB.Exec(`INSERT INTO run_computer_targets(run_id,tenant_id,space_id,computer_id) VALUES('run-1','tenant',?,?)`, space.ID, comp.ID); err != nil {
		t.Fatal(err)
	}
	runCtx := context.WithValue(ctx, computerRunKey{}, "run-1")
	execTarget, err := h.resolveExecutionGuard(runCtx, "tenant", agent.ID, session.ID, nil)
	if err != nil {
		t.Fatalf("resolveExecutionGuard failed: %v", err)
	}
	wantRoot := "/srv/zakura/computers/" + reserved.RuntimeID + "/workspace"
	if execTarget.hostRoot != wantRoot {
		t.Fatalf("expected hostRoot %q, got %q", wantRoot, execTarget.hostRoot)
	}

	// 5. Verify Commands (host.exec) & sandbox downgrade refusal.
	if _, err := h.computerContainerExec(ctx, execTarget, "sandbox", 5000, "bash", "-lc", "echo hi"); err == nil || !strings.Contains(err.Error(), "refusing downgrade") {
		t.Fatalf("expected sandbox downgrade refusal, got %v", err)
	}
	execRes, err := h.computerContainerExec(ctx, execTarget, "host", 5000, "bash", "-lc", "echo hi")
	if err != nil {
		t.Fatalf("remoteAgent host.exec failed: %v", err)
	}
	if execRes["executionMode"] != "host" || execRes["isolated"] != false || execRes["stdout"] != "hello from host\n" {
		t.Fatalf("unexpected exec result: %+v", execRes)
	}
	mu.Lock()
	gotWD := lastExec["workingDir"]
	mu.Unlock()
	if gotWD != wantRoot {
		t.Fatalf("expected host.exec workingDir=%q, got %v", wantRoot, gotWD)
	}

	// 6. Verify Files (remoteWorkspace scoped to wantRoot).
	pinnedCtx := context.WithValue(runCtx, computerExecKey{}, execTarget)
	rw, selected, err := h.remoteWorkspace(pinnedCtx, "tenant", agent.ID)
	if err != nil || !selected || rw == nil {
		t.Fatalf("remoteWorkspace failed: selected=%v err=%v", selected, err)
	}
	if _, err := rw.write(pinnedCtx, "/note.txt", []byte("remote host data")); err != nil {
		t.Fatalf("rw.write failed: %v", err)
	}
	rawData, _, err := rw.read(pinnedCtx, "/note.txt", 1024)
	if err != nil || string(rawData) != "remote host data" {
		t.Fatalf("rw.read failed: %q err=%v", string(rawData), err)
	}

	// 7. Verify PTY (host.pty.start & host.pty.close with streamOwner).
	ptyExec, err := h.resolveComputerTerminal(runCtx, "tenant", space.ID, comp.ID, session.ID)
	if err != nil {
		t.Fatalf("resolveComputerTerminal failed: %v", err)
	}
	stream, err := h.startComputerPTY(ctx, ptyExec, 100, 30, func(string, []byte) {})
	if err != nil {
		t.Fatalf("startComputerPTY failed: %v", err)
	}
	if stream.closeMethod != "host.pty.close" {
		t.Fatalf("expected closeMethod host.pty.close, got %q", stream.closeMethod)
	}
	if err := stream.close(); err != nil {
		t.Fatalf("stream.close failed: %v", err)
	}
	mu.Lock()
	gotPTYWD := lastPTYStart["workingDir"]
	gotClosedOwner := ptyClosedWithOwner
	mu.Unlock()
	if gotPTYWD != wantRoot || gotClosedOwner != "owner-remote-1" {
		t.Fatalf("unexpected PTY lifecycle: wd=%v closedOwner=%q", gotPTYWD, gotClosedOwner)
	}
}
