package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/computers"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

type sessionResourceRig struct {
	h       *handler
	spaceID string
	agentID string
	chatID  string
	call    func(method, path, body string) *httptest.ResponseRecorder
}

func newSessionResourceRig(t *testing.T) sessionResourceRig {
	t.Helper()
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	h := &handler{deps: d, store: NewStore(d)}
	ctx := context.Background()
	space, err := h.store.CreateSpace(ctx, "tenant", Space{Name: "Resources"})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := h.store.CreateAgent(ctx, "tenant", Agent{Name: "A", SpaceID: space.ID})
	if err != nil {
		t.Fatal(err)
	}
	chat, err := h.store.CreateSession(ctx, "tenant", "", agent.ID, Session{})
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	h.registerComputers(router)
	owner := httpx.Principal{TenantID: "tenant", Role: "owner", UserID: "user"}
	call := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req = req.WithContext(httpx.WithPrincipal(req.Context(), owner))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	return sessionResourceRig{h: h, spaceID: space.ID, agentID: agent.ID, chatID: chat.ID, call: call}
}

func (rig sessionResourceRig) resources(t *testing.T) sessionResources {
	t.Helper()
	w := rig.call("GET", "/agents/"+rig.agentID+"/cloud/sessions/"+rig.chatID+"/resources", "")
	if w.Code != 200 {
		t.Fatalf("resources: %d %s", w.Code, w.Body)
	}
	var out sessionResources
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func decodeComputerError(t *testing.T, w *httptest.ResponseRecorder) computerErrorBody {
	t.Helper()
	var out computerErrorBody
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("error body: %s", w.Body)
	}
	return out
}

// A chat whose chosen computer is being deleted, then deleted: the run target
// falls back to the server computer, the chat is told with a session event,
// and the resource check reports it until acknowledged or a computer is chosen.
func TestDeletedComputerNotifiesChat(t *testing.T) {
	rig := newSessionResourceRig(t)
	d := rig.h.deps
	if err := d.Gorm.Exec(`INSERT INTO computers(id,tenant_id,space_id,name,provider,created_at,updated_at) VALUES('cloud','tenant',?,'云电脑','e2b','now','now')`, rig.spaceID).Error; err != nil {
		t.Fatal(err)
	}
	selection := "/agents/" + rig.agentID + "/cloud/sessions/" + rig.chatID + "/computer"
	if w := rig.call("PUT", selection, `{"computerId":"cloud"}`); w.Code != 200 {
		t.Fatalf("select: %d %s", w.Code, w.Body)
	}
	if got := rig.resources(t); got.Computer != nil {
		t.Fatalf("usable computer flagged: %+v", got.Computer)
	}

	// Deletion fenced but not finished: the chat still points at the computer,
	// and the runtime routes answer with a code instead of raw English.
	if err := d.Gorm.Exec(`UPDATE computers SET deletion_pending=TRUE WHERE id='cloud'`).Error; err != nil {
		t.Fatal(err)
	}
	got := rig.resources(t).Computer
	if got == nil || got.Code != computers.CodeDeleting || !got.Selected || got.ComputerName != "云电脑" || got.Fallback.ComputerID == "" {
		t.Fatalf("deleting: %+v", got)
	}
	w := rig.call("POST", "/spaces/"+rig.spaceID+"/computers/cloud/runtimes?session="+rig.chatID, "")
	if body := decodeComputerError(t, w); w.Code != 409 || body.Code != computers.CodeDeleting {
		t.Fatalf("reserve while deleting: %d %s", w.Code, w.Body)
	}
	if err := d.Gorm.Exec(`UPDATE computers SET deletion_pending=FALSE WHERE id='cloud'`).Error; err != nil {
		t.Fatal(err)
	}

	if w := rig.call("DELETE", "/spaces/"+rig.spaceID+"/computers/cloud", ""); w.Code != 200 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	var events int64
	d.Gorm.Table("cloud_agent_events").Where("session_id=? AND type=?", rig.chatID, sessionComputerReleasedEvent).Count(&events)
	if events != 1 {
		t.Fatalf("release events: %d", events)
	}
	got = rig.resources(t).Computer
	if got == nil || got.Code != computers.CodeDeleted || got.Selected || got.ComputerID != "cloud" || got.ComputerName != "云电脑" || got.EventSeq == 0 || got.Fallback.ComputerID == "" {
		t.Fatalf("deleted: %+v", got)
	}
	// The next Run already uses the server computer.
	if c, explicit, err := rig.h.computerStore().SessionComputer(context.Background(), "tenant", rig.spaceID, rig.chatID); err != nil || explicit || !c.IsServer() {
		t.Fatalf("fallback: %+v %v %v", c, explicit, err)
	}

	ack := "/agents/" + rig.agentID + "/cloud/sessions/" + rig.chatID + "/resources/acknowledge"
	if w := rig.call("POST", ack, `{"kind":"computer"}`); w.Code != 200 {
		t.Fatalf("ack: %d %s", w.Code, w.Body)
	}
	if w := rig.call("POST", ack, `{"kind":"computer"}`); w.Code != 200 {
		t.Fatalf("repeated ack: %d %s", w.Code, w.Body)
	}
	if got := rig.resources(t).Computer; got != nil {
		t.Fatalf("acknowledged notice still shown: %+v", got)
	}
	d.Gorm.Table("cloud_agent_events").Where("session_id=? AND type=?", rig.chatID, sessionComputerAckEvent).Count(&events)
	if events != 1 {
		t.Fatalf("ack events: %d", events)
	}
}

// Choosing the workspace in the selector answers the notice too.
func TestSelectingComputerAcknowledgesDeletionNotice(t *testing.T) {
	rig := newSessionResourceRig(t)
	d := rig.h.deps
	if err := d.Gorm.Exec(`INSERT INTO computers(id,tenant_id,space_id,name,provider,created_at,updated_at) VALUES('cloud','tenant',?,'Cloud','e2b','now','now')`, rig.spaceID).Error; err != nil {
		t.Fatal(err)
	}
	selection := "/agents/" + rig.agentID + "/cloud/sessions/" + rig.chatID + "/computer"
	rig.call("PUT", selection, `{"computerId":"cloud"}`)
	if w := rig.call("DELETE", "/spaces/"+rig.spaceID+"/computers/cloud", ""); w.Code != 200 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if rig.resources(t).Computer == nil {
		t.Fatal("missing notice")
	}
	if w := rig.call("PUT", selection, `{"computerId":null}`); w.Code != 200 {
		t.Fatalf("choose workspace: %d %s", w.Code, w.Body)
	}
	if got := rig.resources(t).Computer; got != nil {
		t.Fatalf("notice survived a choice: %+v", got)
	}
}

// Lifecycle routes answer with stable codes, and approval is idempotent: a
// second tab approving an already created or still creating runtime succeeds
// with that runtime, and an expired E2B runtime can be replaced explicitly.
func TestComputerLifecycleCodesAndIdempotentApproval(t *testing.T) {
	rig := newSessionResourceRig(t)
	d := rig.h.deps
	if err := d.Gorm.Exec(`INSERT INTO computers(id,tenant_id,space_id,name,provider,capabilities_json,created_at,updated_at) VALUES('cloud','tenant',?,'Cloud','e2b','["commands"]','now','now')`, rig.spaceID).Error; err != nil {
		t.Fatal(err)
	}
	approved := time.Now().UTC().Format(time.RFC3339Nano)
	seed := func(state computers.State) {
		t.Helper()
		if err := d.Gorm.Exec(`DELETE FROM computer_creation_approvals`).Error; err != nil {
			t.Fatal(err)
		}
		if err := d.Gorm.Exec(`DELETE FROM computer_runtimes`).Error; err != nil {
			t.Fatal(err)
		}
		external := any(nil)
		if state == computers.Ready {
			external = "sandbox"
		}
		if err := d.Gorm.Exec(`INSERT INTO computer_runtimes(id,tenant_id,space_id,computer_id,session_scope,incarnation,create_operation_id,state,external_id,created_at,updated_at) VALUES('rt','tenant',?,'cloud',?,'inc','op',?,?,'now','now')`, rig.spaceID, rig.chatID, string(state), external).Error; err != nil {
			t.Fatal(err)
		}
		if err := d.Gorm.Exec(`INSERT INTO computer_creation_approvals(runtime_id,create_operation_id,approved_by,approved_at) VALUES('rt','op','user',?)`, approved).Error; err != nil {
			t.Fatal(err)
		}
	}
	base := "/spaces/" + rig.spaceID + "/computers/cloud/runtimes"
	approve := func() (*httptest.ResponseRecorder, computerRuntimeResponse) {
		t.Helper()
		w := rig.call("POST", base+"/rt/approve", `{"incarnation":"inc","createOperationId":"op","confirm":true}`)
		var out computerRuntimeResponse
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w, out
	}

	for _, state := range []computers.State{computers.Ready, computers.Creating} {
		seed(state)
		if w, out := approve(); w.Code != 200 || out.State != state || out.RuntimeID != "rt" {
			t.Fatalf("repeated approval of %s: %d %s", state, w.Code, w.Body)
		}
	}

	seed(computers.Unknown)
	w, _ := approve()
	if body := decodeComputerError(t, w); w.Code != 409 || body.Code != computers.CodeCreationUncertain || body.Runtime == nil || body.Runtime.State != computers.Unknown {
		t.Fatalf("uncertain approval: %d %s", w.Code, w.Body)
	}

	w = rig.call("POST", base+"/rt/approve", `{"incarnation":"inc","createOperationId":"stale","confirm":true}`)
	if body := decodeComputerError(t, w); w.Code != 409 || body.Code != computers.CodeStateChanged || body.Runtime == nil || body.Runtime.RuntimeID != "rt" {
		t.Fatalf("stale operation: %d %s", w.Code, w.Body)
	}

	// The deadline reclaimed the sandbox. Reserving reports the ended runtime;
	// replacing it reserves a fresh one that still needs approval.
	seed(computers.Expired)
	w = rig.call("POST", base+"?session="+rig.chatID, "")
	body := decodeComputerError(t, w)
	if w.Code != 409 || body.Code != computers.CodeRuntimeEnded || body.Runtime == nil || body.Runtime.RuntimeID != "rt" {
		t.Fatalf("reserve ended: %d %s", w.Code, w.Body)
	}
	w = rig.call("POST", base+"/rt/replace?session="+rig.chatID, `{"incarnation":"inc","createOperationId":"op","confirm":true}`)
	var fresh computerRuntimeResponse
	if err := json.Unmarshal(w.Body.Bytes(), &fresh); err != nil || w.Code != 200 || fresh.State != computers.PendingApproval || fresh.RuntimeID == "rt" {
		t.Fatalf("replace ended: %d %s", w.Code, w.Body)
	}
	if next := rig.call("POST", base+"?session="+rig.chatID, ""); next.Code != 200 || !strings.Contains(next.Body.String(), fresh.RuntimeID) {
		t.Fatalf("reserve after replace: %d %s", next.Code, next.Body)
	}
}

// The composer learns before sending that the chat's model would fail.
func TestSessionModelProblems(t *testing.T) {
	rig := newSessionResourceRig(t)
	d := rig.h.deps
	ctx := context.Background()
	exec := func(q string, args ...any) {
		t.Helper()
		if err := d.Gorm.Exec(q, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO model_upstreams(id,tenant_id,name,slug,protocol,status,created_at,updated_at) VALUES('up','tenant','Up','up','openai','ready','now','now')`)
	exec(`INSERT INTO model_upstreams(id,tenant_id,name,slug,protocol,status,created_at,updated_at) VALUES('off','tenant','Off','off','openai','disabled','now','now')`)
	exec(`INSERT INTO model_routes(id,tenant_id,name,slug,capability,upstream_id,model,status,created_at,updated_at) VALUES('good','tenant','Good route','good','chat','up','good-model','ready','now','now')`)
	exec(`INSERT INTO model_routes(id,tenant_id,name,slug,capability,upstream_id,model,status,created_at,updated_at) VALUES('paused','tenant','Paused','paused','chat','up','paused-model','disabled','now','now')`)
	exec(`INSERT INTO model_routes(id,tenant_id,name,slug,capability,upstream_id,model,status,created_at,updated_at) VALUES('orphan','tenant','Orphan','orphan','chat','off','orphan-model','ready','now','now')`)
	patch := func(model, route any) {
		t.Helper()
		if _, err := rig.h.store.UpdateSession(ctx, "tenant", rig.agentID, rig.chatID, map[string]any{"model": model, "modelRouteId": route}); err != nil {
			t.Fatal(err)
		}
	}

	if got := rig.resources(t).Model; got != nil {
		t.Fatalf("automatic routing flagged: %+v", got)
	}
	patch("good-model", "good")
	if got := rig.resources(t).Model; got != nil {
		t.Fatalf("ready route flagged: %+v", got)
	}
	for _, tc := range []struct {
		model, route, code, reason string
	}{
		{"gone-model", "deleted-route", modelCodeRouteUnavailable, "route_deleted"},
		{"paused-model", "paused", modelCodeRouteUnavailable, "route_disabled"},
		{"orphan-model", "orphan", modelCodeRouteUnavailable, "upstream_disabled"},
		{"removed-model", "", modelCodeUnavailable, "model_removed"},
		{"paused-model", "", modelCodeUnavailable, "model_disabled"},
	} {
		var route any
		if tc.route != "" {
			route = tc.route
		}
		patch(tc.model, route)
		got := rig.resources(t).Model
		if got == nil || got.Code != tc.code || got.Reason != tc.reason || got.Source != "session" || got.Label != tc.model {
			t.Fatalf("%s/%s: %+v", tc.model, tc.route, got)
		}
		// With no Agent or Space default, clearing the chat's choice routes
		// automatically, which works while any route is ready.
		if got.Fallback == nil || !got.Fallback.Automatic {
			t.Fatalf("%s fallback: %+v", tc.model, got.Fallback)
		}
	}

	// A Space default is what the server falls back to.
	exec(`UPDATE spaces SET config_json=? WHERE id=?`, `{"cloud":{"modelRouteId":"good"}}`, rig.spaceID)
	patch("gone-model", "deleted-route")
	got := rig.resources(t).Model
	if got == nil || got.Fallback == nil || got.Fallback.ModelRouteID != "good" || got.Fallback.Label != "Good route" || got.Fallback.Automatic {
		t.Fatalf("space default fallback: %+v", got)
	}

	// A broken default has nothing to fall back to.
	exec(`UPDATE spaces SET config_json=? WHERE id=?`, `{"cloud":{"modelRouteId":"paused"}}`, rig.spaceID)
	patch(nil, nil)
	got = rig.resources(t).Model
	if got == nil || got.Source != "default" || got.Code != modelCodeRouteUnavailable || got.Fallback != nil {
		t.Fatalf("broken default: %+v", got)
	}
}

// A crash or timeout after approval leaves the runtime unknown. Opening the
// chat reserves the runtime, and that read-only lookup of the same operation
// now settles it instead of showing "创建结果待核实" until someone clicks.
func TestReserveReconcilesUncertainCreation(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	var spaceID string
	h := builtinToolHarness(t, d, "rnr_reconcile", func(method string, params map[string]any) (any, error) {
		switch method {
		case "sys.info":
			return map[string]any{"version": "test", "kind": "computer", "storageRoot": "/srv/zakura", "capabilities": map[string]any{"docker": true}, "hostInfo": map[string]any{}}, nil
		case "host.fs.mkdir":
			return map[string]any{"abs": fmt.Sprintf("/srv/zakura/%s", fmt.Sprint(params["path"]))}, nil
		case "docker.list":
			name, labels := computerContainerIdentity(computers.Runtime{TenantID: "tenant", SpaceID: spaceID, ComputerID: "srv", ID: "rt", Incarnation: "inc", CreateOperationID: "op"})
			return []computerContainer{{DockerID: "observed", Name: name, Image: serverComputerImage, Status: "running", Labels: labels}}, nil
		default:
			return nil, fmt.Errorf("unexpected RPC %s", method)
		}
	})
	space, err := h.store.CreateSpace(context.Background(), "tenant", Space{Name: "Reconcile"})
	if err != nil {
		t.Fatal(err)
	}
	spaceID = space.ID
	if err = d.Gorm.Exec(`INSERT INTO computers(id,tenant_id,space_id,name,provider,runtime_node_id,capabilities_json,created_at,updated_at) VALUES('srv','tenant',?,'Srv','server','node','[]','now','now')`, space.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err = d.Gorm.Exec(`INSERT INTO computer_runtimes(id,tenant_id,space_id,computer_id,session_scope,incarnation,create_operation_id,state,created_at,updated_at) VALUES('rt','tenant',?,'srv','','inc','op','unknown','now','now')`, space.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err = d.Gorm.Exec(`INSERT INTO computer_creation_approvals(runtime_id,create_operation_id,approved_by,approved_at) VALUES('rt','op','admin',?)`, time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)).Error; err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	h.registerComputers(router)
	req := httptest.NewRequest("POST", "/spaces/"+space.ID+"/computers/srv/runtimes", nil)
	req = req.WithContext(httpx.WithPrincipal(req.Context(), httpx.Principal{TenantID: "tenant", Role: "owner", UserID: "user"}))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	var out computerRuntimeResponse
	if err = json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 || out.State != computers.Ready || out.RuntimeID != "rt" {
		t.Fatalf("reserve: %d %s", w.Code, w.Body)
	}
}

// Tool errors from a chat's computer carry the same codes as the HTTP routes.
func TestComputerExecutionErrorsAreCoded(t *testing.T) {
	h, spaceID, agentID, chatID, runCtx := temporaryExecutionRig(t, "rnr_coded", func(method string, params map[string]any) (any, error) {
		if method == "sys.info" {
			return map[string]any{"version": "test", "kind": "server", "storageRoot": "/srv/zakura", "capabilities": map[string]any{"docker": true}}, nil
		}
		return nil, fmt.Errorf("unexpected RPC %s", method)
	})
	if err := h.deps.Gorm.Exec(`INSERT INTO computer_runtimes(id,tenant_id,space_id,computer_id,session_scope,incarnation,create_operation_id,state,created_at,updated_at) VALUES('rt-exp','tenant',?,'temp',?,'inc-exp','op-exp','expired','now','now')`, spaceID, chatID).Error; err != nil {
		t.Fatal(err)
	}
	_, err := h.dispatchAgentTool(runCtx, "tenant", agentID, chatID, "call", "shell_exec", json.RawMessage(`{"command":"echo hi"}`))
	if computers.ErrorCode(err) != computers.CodeRuntimeEnded {
		t.Fatalf("ended runtime: %v", err)
	}
}
