// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
)

func memberWithout(keys ...string) httpx.Principal {
	p := httpx.Principal{TenantID: "tenant-a", UserID: "u1", Role: "member", Permissions: perm.CatalogDefaults()}
	for _, key := range keys {
		p.Permissions = perm.Effective("member", false, "", `{"`+key+`":"deny"}`) & p.Permissions
	}
	return p
}

func assertPermissionDenied(t *testing.T, w *httptest.ResponseRecorder, key string) {
	t.Helper()
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	label, _ := perm.Lookup(key)
	if w.Code != http.StatusForbidden || out["code"] != "permission_denied" || out["permission"] != key || out["error"] != "你没有「"+label.Label+"」权限，请联系管理员。" {
		t.Fatalf("want permission_denied for %s, got %d %s", key, w.Code, w.Body.String())
	}
}

// One representative route per replaced check family: a member denied the
// permission gets the 403 shape; the default member or an owner gets past it.
func TestPermissionGatesPerFamily(t *testing.T) {
	h, r := newTestSecurityHandler(t)
	seedTenant(t, h.deps, "tenant-a")
	seedTestUser(t, h, "u1", "u1@example.test")
	ctx := context.Background()
	space, err := h.store.CreateSpace(ctx, "tenant-a", Space{Name: "S"})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := h.store.CreateAgent(httpx.WithPrincipal(ctx, httpx.Principal{TenantID: "tenant-a", UserID: "u1"}), "tenant-a", Agent{Name: "A", SpaceID: space.ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		key, method, path string
		body              any
	}{
		{perm.AgentsManage, http.MethodPost, "/api/agents", map[string]any{"name": "New", "spaceId": space.ID}},
		{perm.AgentsManage, http.MethodPatch, "/api/agents/" + agent.ID, map[string]any{"name": "Renamed"}},
		{perm.PluginsManage, http.MethodPost, "/api/skills/install", map[string]any{"scope": "tenant", "source": "builtin:find-skills"}},
		{perm.ModelsManage, http.MethodPost, "/api/model-routes", map[string]any{"name": "r"}},
		{perm.SpacesManage, http.MethodPost, "/api/spaces", map[string]any{"name": "Other"}},
		{perm.SpacesManage, http.MethodPatch, "/api/spaces/" + space.ID, map[string]any{"name": "S2"}},
		{perm.SpacesDelete, http.MethodDelete, "/api/spaces/" + space.ID, nil},
		{perm.ComputersManage, http.MethodPost, "/api/agents/" + agent.ID + "/start", map[string]any{}},
		{perm.AutomationsManage, http.MethodPost, "/api/agents/" + agent.ID + "/routines", map[string]any{"name": "R", "triggerKind": "cron", "pattern": "0 * * * *", "prompt": "p"}},
		{perm.DevicesManage, http.MethodPost, "/api/runtime-nodes", map[string]any{"name": "n"}},
		{perm.ApprovalsManage, http.MethodPut, "/api/spaces/" + space.ID + "/approvals", map[string]any{}},
		{perm.NetworkManage, http.MethodPut, "/api/settings/network/security", map[string]any{}},
	} {
		w := serveAs(r, memberWithout(tc.key), tc.method, tc.path, tc.body)
		assertPermissionDenied(t, w, tc.key)
	}
	// Default member: agents and spaces are allowed, deleting a Space is not.
	member := memberWithout()
	if w := serveAs(r, member, http.MethodPost, "/api/agents", map[string]any{"name": "Mine", "spaceId": space.ID}); w.Code != http.StatusCreated {
		t.Fatalf("default member createAgent: %d %s", w.Code, w.Body.String())
	}
	if w := serveAs(r, member, http.MethodPost, "/api/spaces", map[string]any{"name": "Mine"}); w.Code != http.StatusCreated {
		t.Fatalf("default member createSpace: %d %s", w.Code, w.Body.String())
	}
	assertPermissionDenied(t, serveAs(r, member, http.MethodDelete, "/api/spaces/"+space.ID, nil), perm.SpacesDelete)
	// An admin-granted member deletes; owners always may.
	granted := member
	granted.Permissions = perm.Effective("member", false, "", `{"spaces.delete":"allow"}`)
	if w := serveAs(r, granted, http.MethodDelete, "/api/spaces/"+space.ID, nil); w.Code == http.StatusForbidden {
		t.Fatalf("member allowed spaces.delete was refused: %s", w.Body.String())
	}
}

func TestComputersManageGatesWorkspaceStartAndKeyScope(t *testing.T) {
	member := memberWithout()
	if !canManageComputers(member, "") {
		t.Fatal("default member cannot manage computers")
	}
	if canManageComputers(memberWithout(perm.ComputersManage), "") {
		t.Fatal("member denied computers.manage can still manage computers")
	}
	// API key: scope AND the creator's permissions.
	key := httpx.Principal{TenantID: "tenant-a", APIKey: true, APIKeyScopes: `["computers:manage"]`}
	if canManageComputers(key, "") {
		t.Fatal("key whose creator holds nothing manages computers")
	}
	key.Permissions = perm.All
	if !canManageComputers(key, "") {
		t.Fatal("key with scope and creator permission refused")
	}
	key.APIKeyScopes = `["api"]`
	if canManageComputers(key, "") {
		t.Fatal("key without the computers:manage scope manages computers")
	}
	if canManageRuntimeLifecycle(memberWithout(perm.ComputersManage)) || !canManageRuntimeLifecycle(member) {
		t.Fatal("workspace start/stop does not follow computers.manage")
	}
}

func TestSpaceACPLoginFollowsAgentsManage(t *testing.T) {
	call := func(p httpx.Principal) *httptest.ResponseRecorder {
		h := &handler{}
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(httpx.WithPrincipal(context.Background(), p))
		if h.requireACPLoginManage(w, r) {
			w.Code = http.StatusOK
		}
		return w
	}
	if w := call(memberWithout()); w.Code != http.StatusOK {
		t.Fatalf("default member cannot log in to a Space ACP account: %d %s", w.Code, w.Body.String())
	}
	assertPermissionDenied(t, call(memberWithout(perm.AgentsManage)), perm.AgentsManage)
	if w := call(httpx.Principal{TenantID: "tenant-a", Role: "owner"}); w.Code != http.StatusOK {
		t.Fatalf("owner refused: %d", w.Code)
	}
	key := httpx.Principal{TenantID: "tenant-a", APIKey: true, APIKeyScopes: `["acp:manage"]`, Permissions: perm.CatalogDefaults()}
	if w := call(key); w.Code != http.StatusOK {
		t.Fatalf("acp:manage key of a default member refused: %d %s", w.Code, w.Body.String())
	}
	key.Permissions = 0
	assertPermissionDenied(t, call(key), perm.AgentsManage)
	key.APIKeyScopes, key.Permissions = `["api"]`, perm.All
	if w := call(key); w.Code != http.StatusNotFound {
		t.Fatalf("key without acp:manage scope: %d, want the earlier 404", w.Code)
	}
}

// ACP MCP callers act with the user's current permissions.
func TestACPCallersUseTheUsersPermissions(t *testing.T) {
	x := newACPCallerHarness(t)
	if x.p.Permissions != perm.CatalogDefaults() {
		t.Fatalf("ACP MCP actor permissions = %v, want the member defaults", x.p.Permissions.Map())
	}
	if _, err := x.h.deps.DB.Exec(`UPDATE tenant_memberships SET permission_overrides_json='{"agents.manage":"deny"}' WHERE user_id='acp-user'`); err != nil {
		t.Fatal(err)
	}
	grant := x.h.acp.mcpGrants[x.rt.mcpGrantHash]
	again, err := x.rt.currentMCPActor(context.Background(), grant.actor, grant.persistedActor)
	if err != nil {
		t.Fatal(err)
	}
	if again.Can(perm.AgentsManage) || !again.Can(perm.PluginsManage) {
		t.Fatalf("ACP MCP actor did not pick up the new override: %v", again.Permissions.Map())
	}

}

// The acp_agents tool in a Zakura run checks the conversation user's permission.
func TestACPAgentsToolUsesTheUsersPermissions(t *testing.T) {
	a := newACPAgentsHarness(t)
	if _, err := a.h.deps.DB.Exec(`UPDATE tenant_memberships SET permission_overrides_json='{"agents.manage":"deny"}' WHERE user_id='acp-user'`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.run(t, a.user, map[string]any{"action": "create", "id": "denied", "command": "x"}); err == nil || !strings.Contains(err.Error(), "管理 Agent") {
		t.Fatalf("acp_agents tool ran for a user denied agents.manage: %v", err)
	}
	if _, err := a.h.deps.DB.Exec(`UPDATE tenant_memberships SET permission_overrides_json='{}' WHERE user_id='acp-user'`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.run(t, a.user, map[string]any{"action": "create", "id": "allowed", "command": "x"}); err != nil {
		t.Fatalf("acp_agents tool refused a default member: %v", err)
	}
}

// Agent keys: the Agent group intersected with the key's scopes, and the
// agent-bound restrictions still apply on top.
func TestAgentKeyScopesAndBoundRestrictions(t *testing.T) {
	full := httpx.Principal{TenantID: "tenant-a", APIKey: true, AgentID: "ag", SpaceID: "sp", APIKeyScopes: `["*"]`, Permissions: perm.All}
	// Computer configuration refuses agent-bound credentials whatever they hold.
	if canManageComputers(full, "sp") {
		t.Fatal("agent-bound key manages computers")
	}
	// ACP logins refuse agent-bound callers.
	if canManageSpaceACP(full) {
		t.Fatal("agent-bound key manages Space ACP logins")
	}
	// Permission without the scope is not enough.
	narrow := httpx.Principal{TenantID: "tenant-a", APIKey: true, SpaceID: "sp", APIKeyScopes: `["api"]`, Permissions: perm.All}
	if canManageComputers(narrow, "sp") || canManageSpaceACP(narrow) {
		t.Fatal("scope-less key passed a scoped check")
	}
	// interactive-only operations stay closed to every key.
	if interactiveCan(full, perm.ModelsManage) {
		t.Fatal("agent key reached an interactive-only operation")
	}
}

func TestKeyMintedByAgentKeyStaysInThatAgentsGroup(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	h := &handler{deps: d, store: NewStore(d)}
	ctx := context.Background()
	space, err := h.store.CreateSpace(ctx, "tenant", Space{Name: "S"})
	if err != nil {
		t.Fatal(err)
	}
	parentAgent, _ := h.store.CreateAgent(ctx, "tenant", Agent{Name: "Parent", SpaceID: space.ID})
	childAgent, _ := h.store.CreateAgent(ctx, "tenant", Agent{Name: "Child", SpaceID: space.ID})
	if _, err := d.DB.Exec(`INSERT INTO api_keys(id,tenant_id,agent_id,space_id,name,key_prefix,key_hash,scopes,created_at) VALUES('parent','tenant',?,?,'p','zak_parent','h-parent','["api","mcp"]','2026-01-01')`, parentAgent.ID, space.ID); err != nil {
		t.Fatal(err)
	}
	parent := httpx.Principal{TenantID: "tenant", APIKey: true, APIKeyID: "parent", AgentID: parentAgent.ID, SpaceID: space.ID, APIKeyScopes: `["api","mcp"]`}
	minted, err := h.createAgentAPIKey(ctx, parent, childAgent)
	if err != nil {
		t.Fatal(err)
	}
	var group, scopes string
	if err := d.DB.QueryRow(`SELECT COALESCE(permission_agent_id,''),scopes FROM api_keys WHERE id=?`, minted["id"]).Scan(&group, &scopes); err != nil || group != parentAgent.ID || scopes != `["api","mcp"]` {
		t.Fatalf("minted key group=%q scopes=%s err=%v, want the parent's group and scopes", group, scopes, err)
	}
	auth := func() httpx.Principal {
		t.Helper()
		p, err := httpx.AuthenticateToken(ctx, d, minted["rawKey"].(string))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if p := auth(); p.AgentID != childAgent.ID || p.Permissions != perm.CatalogAgentDefaults() {
		t.Fatalf("minted key: agent=%s perms=%v", p.AgentID, p.Permissions.Map())
	}
	// It follows the parent Agent's overrides, not the Agent it is bound to.
	if _, err := d.DB.Exec(`UPDATE agents SET permission_overrides_json='{"agents.manage":"deny"}' WHERE id=?`, parentAgent.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.DB.Exec(`UPDATE agents SET permission_overrides_json='{"devices.manage":"allow"}' WHERE id=?`, childAgent.ID); err != nil {
		t.Fatal(err)
	}
	if p := auth(); p.Can(perm.AgentsManage) || p.Can(perm.DevicesManage) {
		t.Fatalf("minted key holds more than its parent: %v", p.Permissions.Map())
	}
	// A key minted by a user key is a normal Agent key of the new Agent.
	user := httpx.Principal{TenantID: "tenant", UserID: "u", Role: "owner"}
	if _, err := d.DB.Exec(`INSERT INTO users(id,email,password_hash,status,created_at,updated_at) VALUES('u','u@example.test','x','active','2026-01-01','2026-01-01')`); err != nil {
		t.Fatal(err)
	}
	own, err := h.createAgentAPIKey(ctx, user, childAgent)
	if err != nil {
		t.Fatal(err)
	}
	p, err := httpx.AuthenticateToken(ctx, d, own["rawKey"].(string))
	if err != nil || !p.Can(perm.DevicesManage) || p.Can(perm.APIKeysManage) {
		t.Fatalf("user-made Agent key does not follow the Agent group: %v %v", p.Permissions.Map(), err)
	}
}
