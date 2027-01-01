package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Moonrend/Zakura/apps/server/internal/computers"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

type accessRig struct {
	sessionResourceRig
	as func(p httpx.Principal, method, path, body string) *httptest.ResponseRecorder
}

var (
	accessOwner  = httpx.Principal{TenantID: "tenant", Role: "owner", UserID: "user"}
	accessMember = httpx.Principal{TenantID: "tenant", Role: "member", UserID: "member"}
)

func newAccessRig(t *testing.T) accessRig {
	t.Helper()
	rig := newSessionResourceRig(t)
	d := rig.h.deps
	exec := func(q string, args ...any) {
		t.Helper()
		if err := d.Gorm.Exec(q, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO runtime_nodes(id,tenant_id,name,slug,kind,status,storage_root,created_at,updated_at) VALUES('node1','tenant','Box','box','computer','online','/srv/zakura','now','now')`)
	exec(`UPDATE spaces SET runtime_node_id='node1',workspace_kind='container',enable_computer=1 WHERE id=?`, rig.spaceID)
	for _, c := range []struct{ id, provider, node string }{{"tmp", "temporary", "node1"}, {"cloud", "e2b", ""}, {"rail", "railway", ""}, {"ssh", "ssh", ""}, {"remote", "remote_agent", "node1"}} {
		var node any
		if c.node != "" {
			node = c.node
		}
		exec(`INSERT INTO computers(id,tenant_id,space_id,name,provider,runtime_node_id,created_at,updated_at) VALUES(?,'tenant',?,?,?,?,'now','now')`, c.id, rig.spaceID, c.id, c.provider, node)
	}
	router := chi.NewRouter()
	rig.h.registerComputers(router)
	as := func(p httpx.Principal, method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req = req.WithContext(httpx.WithPrincipal(req.Context(), p))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	return accessRig{sessionResourceRig: rig, as: as}
}

func (rig accessRig) access(t *testing.T, p httpx.Principal, session string) (computerAccess, string) {
	t.Helper()
	path := "/agents/" + rig.agentID + "/cloud/computer-access"
	if session != "" {
		path += "?session=" + session
	}
	w := rig.as(p, "GET", path, "")
	if w.Code != 200 {
		t.Fatalf("access: %d %s", w.Code, w.Body)
	}
	var out computerAccess
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out, w.Body.String()
}

func TestWorkbenchViewIndependentOfExecution(t *testing.T) {
	rig := newAccessRig(t)
	base := "/agents/" + rig.agentID + "/cloud"
	selection := base + "/sessions/" + rig.chatID + "/computer"
	if w := rig.as(accessMember, "PUT", selection, `{"computerId":"ssh"}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	server, _ := rig.access(t, accessMember, "")
	view := base + "/computer-access?session=" + rig.chatID + "&computerId="
	for _, id := range []string{server.ComputerID, "tmp"} {
		w := rig.as(accessMember, "POST", view+id, "")
		var got computerAccess
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.ComputerID != id || !got.CanOpenTerminal {
			t.Fatal(w.Code, w.Body)
		}
	}
	if w := rig.as(accessMember, "POST", view+"missing", ""); w.Code != 404 {
		t.Fatal("unknown view fell back to execution", w.Code, w.Body)
	}
	if got, _ := rig.access(t, accessMember, rig.chatID); got.ComputerID != "ssh" {
		t.Fatal("changed execution target", got)
	}
	if err := rig.h.deps.Gorm.Exec(`UPDATE cloud_agent_sessions SET kind='acp' WHERE id=?`, rig.chatID).Error; err != nil {
		t.Fatal(err)
	}
	if w := rig.as(accessMember, "POST", view+"tmp", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"computerId":"tmp"`) {
		t.Fatal(w.Code, w.Body)
	}
	if got, _ := rig.access(t, accessMember, rig.chatID); !got.Fixed || !got.Server {
		t.Fatal("ACP must still run on the server", got)
	}
}

func TestComputerAccessMemberAdminDraftAndSession(t *testing.T) {
	rig := newAccessRig(t)
	d := rig.h.deps

	// Draft: no conversation yet, so the Space server computer.
	admin, _ := rig.access(t, accessOwner, "")
	if !admin.Server || admin.ServerComputerID == "" || admin.ComputerID != admin.ServerComputerID || !admin.CanManage || !admin.CanStart || !admin.CanOpenDesktop || !admin.CanOpenTerminal {
		t.Fatalf("admin draft: %+v", admin)
	}
	member, raw := rig.access(t, accessMember, "")
	if member.CanManage || member.CanStart || member.StartReason != accessForbidden || !member.CanOpenDesktop || !member.CanOpenTerminal || member.Workspace == nil {
		t.Fatalf("member draft: %+v", member)
	}
	for _, field := range []string{"runtimeNodeId", "workspaceImage", "token", "secret"} {
		if strings.Contains(raw, field) {
			t.Fatalf("member sees %s: %s", field, raw)
		}
	}
	// Credentials bound elsewhere learn nothing.
	if w := rig.as(httpx.Principal{TenantID: "tenant", Role: "owner", UserID: "user", AgentID: "other"}, "GET", "/agents/"+rig.agentID+"/cloud/computer-access", ""); w.Code != 403 {
		t.Fatalf("foreign agent key: %d", w.Code)
	}
	if w := rig.as(accessMember, "GET", "/agents/"+rig.agentID+"/cloud/computer-access?session=missing", ""); w.Code != 404 {
		t.Fatalf("missing session: %d", w.Code)
	}

	// A conversation follows its selected computer.
	selection := "/agents/" + rig.agentID + "/cloud/sessions/" + rig.chatID + "/computer"
	for _, tc := range []struct {
		id             string
		terminal       bool
		terminalReason string
	}{
		{"tmp", true, ""},
		{"cloud", false, accessNoTerminal},
		{"rail", true, ""},
		{"ssh", true, ""},
	} {
		if w := rig.as(accessMember, "PUT", selection, `{"computerId":"`+tc.id+`"}`); w.Code != 200 {
			t.Fatalf("select %s: %d %s", tc.id, w.Code, w.Body)
		}
		got, _ := rig.access(t, accessMember, rig.chatID)
		if got.Server || got.ComputerID != tc.id || got.CanStart || got.CanOpenDesktop || got.DesktopReason != accessNoDisplay || got.CanOpenTerminal != tc.terminal || got.TerminalReason != tc.terminalReason {
			t.Fatalf("%s: %+v", tc.id, got)
		}
	}
	if w := rig.as(accessMember, "PUT", selection, `{"computerId":"remote"}`); w.Code != http.StatusConflict {
		t.Fatalf("offline direct host selected: %d %s", w.Code, w.Body)
	}
	rig.as(accessMember, "PUT", selection, `{"computerId":null}`)

	// Without the computer stack the workspace has no display.
	if err := d.Gorm.Exec(`UPDATE spaces SET enable_computer=0 WHERE id=?`, rig.spaceID).Error; err != nil {
		t.Fatal(err)
	}
	if got, _ := rig.access(t, accessMember, rig.chatID); got.CanOpenDesktop || got.DesktopReason != accessNoDisplay || !got.CanOpenTerminal {
		t.Fatalf("no computer stack: %+v", got)
	}
}

// A Space whose runtime node row was deleted is not "offline": start fails at
// once with workspace_node_missing, and access says why.
func TestWorkspaceNodeMissingIsCoded(t *testing.T) {
	rig := newAccessRig(t)
	if err := rig.h.deps.Gorm.Exec(`UPDATE spaces SET runtime_node_id='gone' WHERE id=?`, rig.spaceID).Error; err != nil {
		t.Fatal(err)
	}
	w := rig.as(accessOwner, "POST", "/spaces/"+rig.spaceID+"/computer/start", "")
	if body := decodeComputerError(t, w); w.Code != 409 || body.Code != accessNodeMissing {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	got, _ := rig.access(t, accessOwner, "")
	if got.CanStart || got.StartReason != accessNodeMissing || got.CanOpenDesktop || got.DesktopReason != accessNodeMissing || got.CanOpenTerminal || got.TerminalReason != accessNodeMissing {
		t.Fatalf("access: %+v", got)
	}
}

// A conversation's computer that points at a deleted node row is
// computer_unavailable / node_missing on the resources endpoint and the bar.
func TestSessionComputerOnDeletedNode(t *testing.T) {
	rig := newAccessRig(t)
	selection := "/agents/" + rig.agentID + "/cloud/sessions/" + rig.chatID + "/computer"
	if w := rig.as(accessMember, "PUT", selection, `{"computerId":"tmp"}`); w.Code != 200 {
		t.Fatalf("select: %d %s", w.Code, w.Body)
	}
	if got := rig.resources(t).Computer; got != nil {
		t.Fatalf("live node flagged: %+v", got)
	}
	if err := rig.h.deps.Gorm.Exec(`DELETE FROM runtime_nodes WHERE id='node1'`).Error; err != nil {
		t.Fatal(err)
	}
	got := rig.resources(t).Computer
	if got == nil || got.Code != computers.CodeUnavailable || got.Reason != "node_missing" || !got.Selected || got.ComputerID != "tmp" {
		t.Fatalf("resources: %+v", got)
	}
	access, _ := rig.access(t, accessMember, rig.chatID)
	if access.CanOpenTerminal || access.TerminalReason != accessComputerNodeGone {
		t.Fatalf("access: %+v", access)
	}
}

// Attached providers have no static display grant. An offline direct host
// cannot offer a desktop ticket even if it previously shared its screen.
func TestComputerDesktopTicketPerProvider(t *testing.T) {
	rig := newAccessRig(t)
	for _, provider := range []computers.Provider{computers.Temporary, computers.E2B, computers.Railway, computers.SSH, computers.RemoteAgent} {
		if computers.ProviderSupports(provider, computers.Desktop) {
			t.Fatalf("%s claims a display", provider)
		}
	}
	for _, id := range []string{"tmp", "cloud", "rail", "ssh", "remote"} {
		w := rig.as(accessMember, "POST", "/spaces/"+rig.spaceID+"/computers/"+id+"/desktop-ticket", "")
		if body := decodeComputerError(t, w); w.Code != 409 || body.Code != accessNoDisplay {
			t.Fatalf("%s: %d %s", id, w.Code, w.Body)
		}
	}
	if w := rig.as(accessMember, "POST", "/spaces/"+rig.spaceID+"/computers/missing/desktop-ticket", ""); w.Code != 404 || decodeComputerError(t, w).Code != computers.CodeDeleted {
		t.Fatalf("missing: %d %s", w.Code, w.Body)
	}
	// The server computer goes through the workspace ticket (no runner is
	// connected here, so it fails later, but never as "no display").
	server, err := rig.h.computerStore().ServerComputer(context.Background(), "tenant", rig.spaceID)
	if err != nil {
		t.Fatal(err)
	}
	w := rig.as(accessOwner, "POST", "/spaces/"+rig.spaceID+"/computers/"+server.ID+"/desktop-ticket", "")
	if w.Code == 200 || strings.Contains(w.Body.String(), accessNoDisplay) {
		t.Fatalf("server desktop: %d %s", w.Code, w.Body)
	}
	if w := rig.as(httpx.Principal{TenantID: "tenant", Role: "owner", UserID: "user", SpaceID: "other"}, "POST", "/spaces/"+rig.spaceID+"/computers/tmp/desktop-ticket", ""); w.Code != 403 {
		t.Fatalf("foreign space key: %d", w.Code)
	}
}
