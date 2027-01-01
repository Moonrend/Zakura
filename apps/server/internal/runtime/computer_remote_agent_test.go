package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/computers"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/workspaces"
	"github.com/coder/websocket"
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

func TestDirectComputerSpaceAccess(t *testing.T) {
	d := testDeps(t)
	seedProviderAdmin(t, d, "tenant")
	seedTenant(t, d, "other")
	ctx := t.Context()
	store := NewStore(d)
	first, err := store.CreateSpace(ctx, "tenant", Space{Name: "First"})
	if err != nil {
		t.Fatal(err)
	}
	var mkdir atomic.Int32
	var fileCalls atomic.Int32
	h := builtinToolHarness(t, d, "rnr_direct", func(method string, params map[string]any) (any, error) {
		switch method {
		case "sys.info":
			return map[string]any{"kind": "computer", "storageRoot": "/srv/zakura", "capabilities": map[string]bool{"hostDesktop": true, "host": true, "pty": true}}, nil
		case "workspace.revoke", "sandbox.policy":
			return map[string]bool{"enforced": false}, nil
		case "host.fs.list", "host.fs.read", "host.fs.write":
			fileCalls.Add(1)
			if params["spaceId"] != first.ID || params["root"] == nil || params["root"] == "" {
				return nil, fmt.Errorf("unbound file request %v", params)
			}
			return map[string]any{"path": params["path"], "entries": []any{}, "content": params["root"]}, nil
		case "host.fs.mkdir":
			if mkdir.Add(1) == 1 {
				return nil, fmt.Errorf("lost response")
			}
			return map[string]any{"ok": true, "abs": path.Join(params["root"].(string), params["path"].(string))}, nil
		}
		return nil, fmt.Errorf("unexpected RPC %s", method)
	})
	if err := d.Gorm.Exec(`UPDATE runtime_nodes SET kind='computer' WHERE id='node'`).Error; err != nil {
		t.Fatal(err)
	}
	agent, err := store.CreateAgent(ctx, "tenant", Agent{Name: "Agent", SpaceID: first.ID})
	if err != nil {
		t.Fatal(err)
	}
	chat, err := store.CreateSession(ctx, "tenant", "", agent.ID, Session{})
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	h.registerComputers(router)
	h.registerWorkspace(router)
	router.Post("/agents/{id}/cloud/sessions", h.createSession)
	p := httpx.Principal{TenantID: "tenant", Role: "owner", UserID: "provider-admin-tenant", SessionID: "provider-session-tenant"}
	call := func(method, url, body string, code int) string {
		t.Helper()
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req.WithContext(httpx.WithPrincipal(ctx, p)))
		if w.Code != code {
			t.Fatalf("%s %s: %d %s", method, url, w.Code, w.Body)
		}
		return w.Body.String()
	}
	selection := "/agents/" + agent.ID + "/cloud/sessions/" + chat.ID + "/computer"
	access := "/spaces/" + first.ID + "/direct-computers/node"
	if err := d.Gorm.Exec(`INSERT INTO runtime_nodes(id,tenant_id,name,slug,kind,status,storage_root,created_at,updated_at) VALUES('pending','tenant','Pending','pending','computer','offline','/srv/zakura','now','now')`).Error; err != nil {
		t.Fatal(err)
	}
	if result := call("GET", "/runtime-nodes/pending/spaces", "", 200); !strings.Contains(result, `"enabled":true`) {
		t.Fatal(result)
	}
	call("PUT", "/spaces/"+first.ID+"/direct-computers/pending", `{"enabled":false}`, 200)
	if err := d.Gorm.Exec(`UPDATE runtime_nodes SET last_seen_at='now' WHERE id='pending'`).Error; err != nil {
		t.Fatal(err)
	}
	var list []computers.Computer
	if err := json.Unmarshal([]byte(call("GET", selection+"s", "", 200)), &list); err != nil || len(list) != 2 || list[1].Provider != computers.RemoteAgent || list[1].DirectOnline == nil || !*list[1].DirectOnline || mkdir.Load() != 0 {
		t.Fatal(err, list)
	}
	id := list[1].ID
	draft := "/agents/" + agent.ID + "/cloud"
	if result := call("POST", draft+"/computer-access?computerId="+url.QueryEscape(id), "", 200); !strings.Contains(result, `"canOpenDesktop":true`) || !strings.Contains(result, id) {
		t.Fatal("draft failed to prepare the selected computer", result)
	}
	if result := call("GET", selection, "", 200); !strings.Contains(result, `"computerId":null`) {
		t.Fatal("draft modified an existing conversation", result)
	}
	if result := call("POST", "/spaces/"+first.ID+"/computers", `{"provider":"remote_agent","runtimeNodeId":"node"}`, 200); !strings.Contains(result, id) {
		t.Fatal("legacy client created a duplicate", result)
	}
	choose := fmt.Sprintf(`{"computerId":%q}`, id)
	sessions := "/agents/" + agent.ID + "/cloud/sessions"
	initial := fmt.Sprintf(`{"initialComputerId":%q}`, id)
	call("POST", sessions, fmt.Sprintf(`{"kind":"acp","initialComputerId":%q}`, id), 409)
	var created struct{ ID, InitialComputerID string }
	if err := json.Unmarshal([]byte(call("POST", sessions, initial, 201)), &created); err != nil || created.ID == "" || created.InitialComputerID != id {
		t.Fatal(err, created)
	}
	if target, explicit, err := h.computerStore().SessionComputer(ctx, "tenant", first.ID, created.ID); err != nil || !explicit || target.ID != id {
		t.Fatal("first turn selection missing", target, err)
	}
	for i := 0; i < 2; i++ {
		if result := call("PUT", selection, choose, 200); !strings.Contains(result, `"lifecycleAvailable":false`) {
			t.Fatal(result)
		}
	}
	before, err := h.computerStore().ActiveRuntime(ctx, "tenant", first.ID, id, "")
	if err != nil || before.State != computers.Ready || before.RootPath == "" || mkdir.Load() != 2 {
		t.Fatal(err, before, mkdir.Load())
	}
	if result := call("GET", "/agents/"+agent.ID+"/cloud/computer-access?session="+chat.ID, "", 200); !strings.Contains(result, `"canOpenDesktop":true`) {
		t.Fatal(result)
	}
	files := "/computers/" + url.PathEscape(id) + "/fs"
	chatFiles := draft + "/sessions/" + chat.ID + files
	call("GET", draft+files+"/list?path=/", "", 200)
	if got := call("GET", chatFiles+"/read?path=/note.txt", "", 200); !strings.Contains(got, before.RootPath) {
		t.Fatal("wrong computer root", got)
	}
	call("POST", chatFiles+"/write", `{"path":"/note.txt","content":"direct"}`, 200)
	call("GET", draft+"/sessions/missing"+files+"/list", "", 404)
	call("PUT", selection, `{"computerId":null}`, 200)
	// The sidebar can keep viewing the direct host while execution uses the server.
	view := draft + "/computer-access?session=" + chat.ID + "&computerId=" + url.QueryEscape(id)
	if got := call("POST", view, "", 200); !strings.Contains(got, `"canOpenDesktop":true`) || !strings.Contains(got, `"canOpenTerminal":true`) {
		t.Fatal("missing direct host channels", got)
	}
	call("POST", chatFiles+"/write", `{"path":"/note.txt","content":"direct"}`, 200)
	for _, channel := range []string{"desktop", "terminal"} {
		raw := call("POST", "/spaces/"+first.ID+"/computers/"+url.PathEscape(id)+"/"+channel+"-ticket", fmt.Sprintf(`{"sessionId":%q}`, chat.ID), 200)
		var response struct{ Ticket string }
		if err := json.Unmarshal([]byte(raw), &response); err != nil {
			t.Fatal(err)
		}
		ticket, err := h.verifyComputerChannel(ctx, response.Ticket, first.ID, id, channel)
		if err != nil || ticket.SessionID != chat.ID || ticket.RuntimeID != before.ID {
			t.Fatal("wrong sidebar target", channel, err)
		}
	}
	if target, explicit, err := h.computerStore().SessionComputer(ctx, "tenant", first.ID, chat.ID); err != nil || explicit || !target.IsServer() {
		t.Fatal("sidebar changed the next run", target, err)
	}
	call("PUT", selection, choose, 200)
	p.Role = "member"
	call("PUT", access, `{"enabled":false}`, 403)
	p.Role = "owner"
	call("PUT", access, `{}`, 400)
	call("PUT", access, `{"enabled":false}`, 200)
	call("GET", draft+files+"/list", "", 404)
	call("GET", chatFiles+"/list", "", 404)
	call("POST", view, "", 404)
	if fileCalls.Load() != 4 {
		t.Fatal("invalid session or revoked request reached the direct computer", fileCalls.Load())
	}
	if result := call("GET", selection+"s", "", 200); strings.Contains(result, "remote_agent") {
		t.Fatal(result)
	}
	if result := call("GET", selection, "", 200); !strings.Contains(result, `"computerId":null`) {
		t.Fatal(result)
	}
	call("PUT", selection, choose, 404)
	call("POST", sessions, initial, 404)
	if _, err := store.createSessionWithComputer(ctx, "tenant", "", agent.ID, Session{}, id); err == nil {
		t.Fatal("draft creation ignored a concurrent revoke")
	}
	if rows, err := store.ListSessions(ctx, "tenant", agent.ID, nil, 10, 0); err != nil || len(rows) != 2 {
		t.Fatal("failed selections left empty sessions", len(rows), err)
	}
	if err := h.computerStore().SetSessionDefault(ctx, "tenant", first.ID, chat.ID, id); err == nil {
		t.Fatal("stale write selected a disabled device")
	}
	if notice, err := h.sessionComputerProblem(ctx, "tenant", first.ID, chat.ID); err != nil || notice == nil || notice.Reason != "disabled" || notice.Selected {
		t.Fatal("missing access change notice", notice, err)
	}
	second, err := store.CreateSpace(ctx, "tenant", Space{Name: "Second"})
	if err != nil {
		t.Fatal(err)
	}
	if result := call("GET", "/spaces/"+second.ID+"/computers", "", 200); !strings.Contains(result, "remote_agent") || strings.Contains(result, id) {
		t.Fatal(result)
	}
	if result := call("GET", "/runtime-nodes/node/spaces", "", 200); strings.Count(result, `"enabled":true`) != 1 || strings.Count(result, `"enabled":false`) != 1 {
		t.Fatal(result)
	}
	if result := call("GET", "/spaces/"+first.ID+"/direct-computers", "", 200); !strings.Contains(result, `"enabled":false`) {
		t.Fatal(result)
	}
	p.SpaceID = second.ID
	call("GET", "/runtime-nodes/node/spaces", "", 403)
	call("PUT", access, `{"enabled":true}`, 403)
	p.SpaceID = ""
	p.TenantID = "other"
	if result := call("GET", "/runtime-nodes/node/spaces", "", 200); result != "[]\n" && result != "[]" {
		t.Fatal(result)
	}
	p.TenantID = "tenant"
	call("PUT", access, `{"enabled":true}`, 200)
	call("PUT", selection, choose, 200)
	after, err := h.computerStore().ActiveRuntime(ctx, "tenant", first.ID, id, "")
	if err != nil || before.ID != after.ID || before.RootPath != after.RootPath {
		t.Fatal(err, after)
	}
	if err := h.removeRuntimeNode(ctx, "tenant", "node"); err != nil {
		t.Fatal(err)
	}
	if notice, err := h.sessionComputerProblem(ctx, "tenant", first.ID, chat.ID); err != nil || notice == nil || notice.Code != computers.CodeDeleted || notice.Selected {
		t.Fatal("missing device removal notice", notice, err)
	}
	if result := call("GET", selection+"s", "", 200); strings.Contains(result, "remote_agent") {
		t.Fatal(result)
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
	var clicked atomic.Bool

	h := builtinToolHarness(t, d, "rnr_remote_agent", func(method string, params map[string]any) (any, error) {
		switch method {
		case "sys.info":
			return map[string]any{
				"version":     "test",
				"kind":        "computer",
				"streamOwner": "owner-remote-1",
				"storageRoot": "/srv/zakura",
				"capabilities": map[string]any{
					"hostDesktop":         true,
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
			return map[string]any{"ok": true, "path": rel, "revision": "rev1", "mode": params["mode"], "atomic": params["atomic"]}, nil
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
		case "host.desktop":
			switch params["action"] {
			case "frame":
				return []byte("test-frame"), nil
			case "computer_click":
				clicked.Store(params["x"] == float64(14) && params["y"] == float64(25))
				return map[string]bool{"ok": true}, nil
			case "desktop_info":
				return map[string]string{"display": "macOS"}, nil
			}
			return nil, fmt.Errorf("unexpected desktop action")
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

	if _, err := d.DB.Exec(`UPDATE runtime_nodes SET kind='computer' WHERE id='node'`); err != nil {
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

	// 1. Attach a direct computer without Docker.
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
	attached, err := h.computerStore().Get(ctx, "tenant", space.ID, comp.ID)
	if err != nil || h.hostDisplayAvailable(ctx, attached) {
		t.Fatal("desktop must wait for approval in this space", err)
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
	attached, err = h.computerStore().Get(ctx, "tenant", space.ID, comp.ID)
	if err != nil || !h.hostDisplayAvailable(ctx, attached) {
		t.Fatal("approved desktop missing", err)
	}

	// 4. Resolve execution target for a chat run pinned to this remote_agent computer.
	if _, err := d.DB.Exec(`INSERT INTO run_computer_targets(run_id,tenant_id,space_id,computer_id) VALUES('run-1','tenant',?,?)`, space.ID, comp.ID); err != nil {
		t.Fatal(err)
	}
	runCtx := context.WithValue(ctx, computerRunKey{}, "run-1")
	if err := h.authorizeToolComputer(runCtx, "tenant", space.ID, session.ID, "computer_screenshot", nil); err != nil {
		t.Fatal(err)
	}
	catalog, err := h.runListComputers(runCtx, "tenant", agent.ID, session.ID)
	var listed struct{ Computers []computers.Computer }
	if err != nil || json.Unmarshal(catalog, &listed) != nil {
		t.Fatal("cannot list computers", err)
	}
	var offered bool
	for _, item := range listed.Computers {
		if item.ID == comp.ID {
			offered = item.Has(computers.Desktop)
		}
	}
	if !offered {
		t.Fatal("direct desktop missing from live computer catalog")
	}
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
	if out, err := h.runBuiltinToolDesktop(pinnedCtx, "tenant", agent.ID, "desktop_info", nil); err != nil || !strings.Contains(string(out), "macOS") {
		t.Fatalf("direct desktop tool: %s %v", out, err)
	}
	shot, err := h.runBuiltinToolDesktop(pinnedCtx, "tenant", agent.ID, "computer_screenshot", nil)
	var saved struct {
		Path string
		Size int
	}
	if err != nil || json.Unmarshal(shot, &saved) != nil || !strings.HasPrefix(saved.Path, "/.zakura/screenshots/") || saved.Size != len("test-frame") {
		t.Fatalf("direct screenshot: %s %v", shot, err)
	}
	mu.Lock()
	content := files[wantRoot+"::"+saved.Path]
	mu.Unlock()
	if content != "test-frame" {
		t.Fatal("screenshot not written in approved host workspace")
	}
	owner = acpLoginPrincipal()
	base := "/spaces/" + space.ID + "/computers/" + comp.ID
	w = call("POST", base+"/desktop-ticket", `{}`)
	var issued struct {
		Ticket      string
		HostDesktop bool
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &issued) != nil || !issued.HostDesktop {
		t.Fatalf("desktop issue: %d %s", w.Code, w.Body)
	}
	if _, err := h.verifyComputerTicket(ctx, issued.Ticket, space.ID, comp.ID); err == nil {
		t.Fatal("desktop credential accepted for terminal")
	}
	desktopTicket, err := h.verifyComputerChannel(ctx, issued.Ticket, space.ID, comp.ID, "desktop")
	if err != nil || h.renewComputerTerminal(ctx, desktopTicket) != nil {
		t.Fatal("could not renew approved desktop", err)
	}
	activePTY, err := h.startComputerPTY(ctx, ptyExec, 100, 30, func(string, []byte) {})
	if err != nil {
		t.Fatal(err)
	}
	defer activePTY.close()
	if activePTY.write([]byte("a")) != nil || activePTY.resize(90, 25) != nil {
		t.Fatal("approved terminal rejected input")
	}
	router.Get("/spaces/{id}/computers/{cid}/desktop-proxy", h.computerDesktopProxy)
	router.Get("/spaces/{id}/computers/{cid}/terminal-proxy", h.computerTerminalProxy)
	proxy := httptest.NewServer(router)
	defer proxy.Close()
	wsCtx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	u := "ws" + strings.TrimPrefix(proxy.URL, "http") + base + "/desktop-proxy?token=" + issued.Ticket
	ws, _, err := websocket.Dial(wsCtx, u, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	for _, input := range []string{`{"action":"computer_click","x":14,"y":25}`, `{"action":"frame"}`} {
		if err := ws.Write(wsCtx, websocket.MessageText, []byte(input)); err != nil {
			t.Fatal(err)
		}
	}
	typ, frame, err := ws.Read(wsCtx)
	if err != nil || typ != websocket.MessageBinary || string(frame) != "test-frame" || !clicked.Load() {
		t.Fatalf("host desktop input/frame: %v %q", err, frame)
	}
	if _, resp, err := websocket.Dial(wsCtx, u, nil); err == nil || resp == nil || resp.StatusCode != 401 {
		t.Fatal("ticket reused")
	}
	if err := d.Gorm.Exec(`UPDATE runtime_nodes SET is_shared=TRUE WHERE id='node'`).Error; err != nil {
		t.Fatal(err)
	}
	if h.hostDisplayAvailable(ctx, execTarget.computer) {
		t.Fatal("shared host offered desktop")
	}
	if activePTY.write([]byte("b")) == nil || activePTY.resize(120, 40) == nil || h.renewComputerTerminal(ctx, desktopTicket) == nil {
		t.Fatal("open terminal or desktop retained access to a shared host")
	}
	if w := call("POST", base+"/terminal-ticket", `{}`); w.Code != http.StatusConflict {
		t.Fatalf("shared host terminal ticket: %d", w.Code)
	}
	if _, _, err := h.remoteWorkspace(pinnedCtx, "tenant", agent.ID); err == nil {
		t.Fatal("shared host still offered files")
	}
	if err := h.authorizeToolComputer(runCtx, "tenant", space.ID, session.ID, "computer_screenshot", nil); err == nil {
		t.Fatal("desktop access survived sharing")
	}
	if err := ws.Write(wsCtx, websocket.MessageText, []byte(`{"action":"frame"}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ws.Read(wsCtx); err == nil || wsCtx.Err() != nil {
		t.Fatalf("open desktop did not disconnect after sharing: %v", err)
	}
	if err := d.Gorm.Exec(`UPDATE runtime_nodes SET is_shared=FALSE WHERE id='node'`).Error; err != nil {
		t.Fatal(err)
	}
	// Disabling a legacy attachment also revokes already resolved targets.
	issue := func(kind string) string {
		t.Helper()
		w := call("POST", base+"/"+kind+"-ticket", `{}`)
		var response struct{ Ticket string }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil || response.Ticket == "" {
			t.Fatal(w.Code, w.Body)
		}
		return "ws" + strings.TrimPrefix(proxy.URL, "http") + base + "/" + kind + "-proxy?token=" + response.Ticket
	}
	unused := issue("desktop")
	terminal, _, err := websocket.Dial(wsCtx, issue("terminal"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer terminal.CloseNow()
	if _, data, err := terminal.Read(wsCtx); err != nil || !strings.Contains(string(data), `"type":"ready"`) {
		t.Fatalf("terminal not ready: %s %v", data, err)
	}
	desktop, _, err := websocket.Dial(wsCtx, issue("desktop"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer desktop.CloseNow()
	if err := desktop.Write(wsCtx, websocket.MessageText, []byte(`{"action":"frame"}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := desktop.Read(wsCtx); err != nil {
		t.Fatal(err)
	}
	owner = httpx.Principal{TenantID: "tenant", Role: "owner", UserID: "user-1"}
	accessPath := "/spaces/" + space.ID + "/direct-computers/node"
	if w := call("PUT", accessPath, `{"enabled":false}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	for _, conn := range []*websocket.Conn{desktop, terminal} {
		if _, _, err := conn.Read(wsCtx); err == nil || wsCtx.Err() != nil {
			t.Fatalf("revoked socket still open: %v", err)
		}
	}
	if h.hostDisplayAvailable(ctx, attached) || h.directRuntimeCurrent(ctx, execTarget) || activePTY.write([]byte("a")) == nil || h.renewComputerTerminal(ctx, desktopTicket) == nil {
		t.Fatal("disabled direct computer retained access")
	}
	if _, _, err := rw.read(pinnedCtx, "/note.txt", 1024); err == nil {
		t.Fatal("file handle retained access after revocation")
	}
	if _, err := h.resolveExecutionGuard(runCtx, "tenant", agent.ID, session.ID, nil); err == nil {
		t.Fatal("pinned execution escaped revocation")
	}
	if w := call("PUT", accessPath, `{"enabled":true}`); w.Code != 200 || !h.hostDisplayAvailable(ctx, attached) {
		t.Fatal(w.Code, w.Body)
	}
	if _, resp, err := websocket.Dial(wsCtx, unused, nil); err == nil || resp == nil || resp.StatusCode != 401 {
		t.Fatal("unused desktop ticket survived disable and re-enable", err)
	}
	if err := d.Gorm.Exec(`UPDATE computer_runtimes SET root_path='/replacement' WHERE id=?`, reserved.RuntimeID).Error; err != nil {
		t.Fatal(err)
	}
	if h.directRuntimeCurrent(ctx, execTarget) || h.renewComputerTerminal(ctx, desktopTicket) == nil || activePTY.write([]byte("c")) == nil {
		t.Fatal("old execution followed a changed host directory")
	}
	if err := d.Gorm.Exec(`UPDATE computer_runtimes SET state='disconnected',root_path=? WHERE id=?`, wantRoot, reserved.RuntimeID).Error; err != nil {
		t.Fatal(err)
	}
	if h.hostDisplayAvailable(ctx, attached) || h.directRuntimeCurrent(ctx, execTarget) {
		t.Fatal("disconnected runtime retained desktop access through a live node")
	}
}
