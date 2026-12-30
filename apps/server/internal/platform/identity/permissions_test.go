package identity_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/identity"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
	"github.com/go-chi/chi/v5"
)

// inviteMember adds a new member to the owner's team and returns their session.
func inviteMember(t *testing.T, r http.Handler, owner, email string) string {
	t.Helper()
	invite := call(t, r, http.MethodPost, "/api/tenant/invites", map[string]any{"email": email, "role": "member"}, owner)
	if invite.Code != http.StatusCreated {
		t.Fatalf("invite: %d %s", invite.Code, invite.Body.String())
	}
	var inv struct {
		Token string `json:"token"`
	}
	decode(t, invite, &inv)
	accepted := call(t, r, http.MethodPost, "/api/invites/"+inv.Token+"/accept", map[string]any{"email": email, "password": "member-password-123", "name": "Member"}, "")
	if accepted.Code != http.StatusOK {
		t.Fatalf("accept: %d %s", accepted.Code, accepted.Body.String())
	}
	var out struct {
		Session string `json:"session"`
		Role    string `json:"role"`
	}
	decode(t, accepted, &out)
	if out.Role != "member" || out.Session == "" {
		t.Fatalf("accept did not make a member: %s", accepted.Body.String())
	}
	return out.Session
}

type permissionsBody struct {
	Role        string          `json:"role"`
	Permissions map[string]bool `json:"permissions"`
}

func myPermissions(t *testing.T, r http.Handler, session string) permissionsBody {
	t.Helper()
	rr := call(t, r, http.MethodGet, "/api/me/permissions", nil, session)
	if rr.Code != 200 {
		t.Fatalf("me/permissions: %d %s", rr.Code, rr.Body.String())
	}
	var out permissionsBody
	decode(t, rr, &out)
	return out
}

type memberRow struct {
	ID          string            `json:"id"`
	UserID      string            `json:"userId"`
	Role        string            `json:"role"`
	Permissions map[string]bool   `json:"permissions"`
	Overrides   map[string]string `json:"overrides"`
}

func members(t *testing.T, r http.Handler, session string) []memberRow {
	t.Helper()
	rr := call(t, r, http.MethodGet, "/api/tenant/members", nil, session)
	if rr.Code != 200 {
		t.Fatalf("members: %d %s", rr.Code, rr.Body.String())
	}
	var out struct {
		Members []memberRow `json:"members"`
	}
	decode(t, rr, &out)
	return out.Members
}

func memberByRole(t *testing.T, rows []memberRow, role string) memberRow {
	t.Helper()
	for _, row := range rows {
		if row.Role == role {
			return row
		}
	}
	t.Fatalf("no %s in %#v", role, rows)
	return memberRow{}
}

func TestTenantPermissionsContract(t *testing.T) {
	for _, multiTenant := range []bool{true, false} {
		deps := testDeps(t)
		deps.MultiTenant = multiTenant
		r := chi.NewRouter()
		identity.RegisterRoutes(r, deps)
		owner := setupUser(t, r, "perm-owner@example.com", "Perm Team")
		member := inviteMember(t, r, owner, "perm-member@example.com")

		// Owners hold everything; /api/me carries the same map.
		if got := myPermissions(t, r, owner); got.Role != "owner" || len(got.Permissions) != len(perm.Catalog) || !allTrue(got.Permissions) {
			t.Fatalf("owner permissions: %#v", got)
		}
		me := call(t, r, http.MethodGet, "/api/me", nil, member)
		var meBody struct {
			Permissions map[string]bool `json:"permissions"`
		}
		decode(t, me, &meBody)
		got := myPermissions(t, r, member)
		if got.Role != "member" || !got.Permissions[perm.AgentsManage] || got.Permissions[perm.SpacesDelete] || got.Permissions[perm.AuditView] || meBody.Permissions[perm.AgentsManage] != true {
			t.Fatalf("member defaults: %#v /api/me=%v", got, meBody.Permissions)
		}

		// Granting is admin-only and never grantable.
		for _, c := range []struct{ method, path string }{{http.MethodGet, "/api/tenant/permissions"}, {http.MethodPut, "/api/tenant/permissions/member-defaults"}, {http.MethodPut, "/api/tenant/members/x/permissions"}} {
			if rr := call(t, r, c.method, c.path, map[string]any{"permissions": map[string]bool{}, "overrides": map[string]any{}}, member); rr.Code != http.StatusForbidden {
				t.Fatalf("member %s %s: %d", c.method, c.path, rr.Code)
			}
		}
		catalog := call(t, r, http.MethodGet, "/api/tenant/permissions", nil, owner)
		var cat struct {
			Catalog        []perm.Definition `json:"catalog"`
			MemberDefaults map[string]bool   `json:"memberDefaults"`
		}
		decode(t, catalog, &cat)
		if len(cat.Catalog) != len(perm.Catalog) || cat.Catalog[0].Label != "管理 Agent" || cat.Catalog[0].Group != "Agent 与插件" || cat.MemberDefaults[perm.UsageView] {
			t.Fatalf("catalog: %s", catalog.Body.String())
		}

		// Changing member defaults takes effect on the member's next request.
		if rr := call(t, r, http.MethodPut, "/api/tenant/permissions/member-defaults", map[string]any{"permissions": map[string]bool{"unknown.key": true}}, owner); rr.Code != http.StatusBadRequest {
			t.Fatalf("unknown key accepted: %d", rr.Code)
		}
		put := call(t, r, http.MethodPut, "/api/tenant/permissions/member-defaults", map[string]any{"permissions": map[string]bool{perm.UsageView: true, perm.PluginsManage: false}}, owner)
		var defaults struct {
			MemberDefaults map[string]bool `json:"memberDefaults"`
		}
		decode(t, put, &defaults)
		if put.Code != 200 || !defaults.MemberDefaults[perm.UsageView] || defaults.MemberDefaults[perm.PluginsManage] || !defaults.MemberDefaults[perm.AgentsManage] {
			t.Fatalf("member defaults update: %d %s", put.Code, put.Body.String())
		}
		if got := myPermissions(t, r, member); !got.Permissions[perm.UsageView] || got.Permissions[perm.PluginsManage] {
			t.Fatalf("member did not see the new defaults: %v", got.Permissions)
		}

		// Per-member overrides.
		rows := members(t, r, owner)
		m := memberByRole(t, rows, "member")
		ownerRow := memberByRole(t, rows, "owner")
		if m.UserID == "" || m.Overrides == nil || len(m.Permissions) != len(perm.Catalog) || !allTrue(ownerRow.Permissions) {
			t.Fatalf("members payload: %#v", rows)
		}
		for _, bad := range []map[string]any{{"unknown.key": "allow"}, {perm.AuditView: "maybe"}} {
			if rr := call(t, r, http.MethodPut, "/api/tenant/members/"+m.ID+"/permissions", map[string]any{"overrides": bad}, owner); rr.Code != http.StatusBadRequest {
				t.Fatalf("bad override %v accepted: %d", bad, rr.Code)
			}
		}
		if rr := call(t, r, http.MethodPut, "/api/tenant/members/"+ownerRow.ID+"/permissions", map[string]any{"overrides": map[string]any{perm.AgentsManage: "deny"}}, owner); rr.Code != http.StatusConflict {
			t.Fatalf("override on an owner: %d %s", rr.Code, rr.Body.String())
		}
		set := call(t, r, http.MethodPut, "/api/tenant/members/"+m.ID+"/permissions", map[string]any{"overrides": map[string]any{perm.AgentsManage: "deny", perm.AuditView: "allow"}}, owner)
		var setBody struct {
			Permissions map[string]bool   `json:"permissions"`
			Overrides   map[string]string `json:"overrides"`
		}
		decode(t, set, &setBody)
		if set.Code != 200 || setBody.Permissions[perm.AgentsManage] || !setBody.Permissions[perm.AuditView] || setBody.Overrides[perm.AgentsManage] != "deny" {
			t.Fatalf("set overrides: %d %s", set.Code, set.Body.String())
		}
		if got := myPermissions(t, r, member); got.Permissions[perm.AgentsManage] || !got.Permissions[perm.AuditView] {
			t.Fatalf("member did not see the overrides: %v", got.Permissions)
		}
		// audit.view now opens the audit log; without it the 403 has the contract shape.
		if rr := call(t, r, http.MethodGet, "/api/tenant/audit", nil, member); rr.Code != 200 {
			t.Fatalf("audit with audit.view: %d %s", rr.Code, rr.Body.String())
		}
		reset := call(t, r, http.MethodPut, "/api/tenant/members/"+m.ID+"/permissions", map[string]any{"overrides": map[string]any{perm.AgentsManage: nil, perm.AuditView: nil}}, owner)
		setBody.Permissions, setBody.Overrides = nil, nil
		decode(t, reset, &setBody)
		if len(setBody.Overrides) != 0 || !setBody.Permissions[perm.AgentsManage] {
			t.Fatalf("null did not restore the default: %s", reset.Body.String())
		}
		denied := call(t, r, http.MethodGet, "/api/tenant/audit", nil, member)
		var deniedBody map[string]any
		_ = json.Unmarshal(denied.Body.Bytes(), &deniedBody)
		if denied.Code != 403 || deniedBody["code"] != "permission_denied" || deniedBody["permission"] != perm.AuditView || deniedBody["error"] != "你没有「查看审计日志」权限，请联系管理员。" {
			t.Fatalf("403 shape: %d %s", denied.Code, denied.Body.String())
		}

		// Every change wrote an audit row with before and after.
		rowsAudit, err := deps.DB.Query(`SELECT action,detail_json FROM security_audit_logs WHERE action IN ('tenant.permissions.member_defaults_updated','tenant.member.permissions_updated') ORDER BY created_at`)
		if err != nil {
			t.Fatal(err)
		}
		var actions []string
		for rowsAudit.Next() {
			var action, detail string
			if err := rowsAudit.Scan(&action, &detail); err != nil {
				t.Fatal(err)
			}
			var d map[string]any
			if json.Unmarshal([]byte(detail), &d) != nil || d["before"] == nil || d["after"] == nil {
				t.Fatalf("audit detail without before/after: %s", detail)
			}
			actions = append(actions, action)
		}
		rowsAudit.Close()
		if len(actions) != 3 || actions[0] != "tenant.permissions.member_defaults_updated" {
			t.Fatalf("audit rows: %v", actions)
		}
	}
}

func allTrue(m map[string]bool) bool {
	for _, on := range m {
		if !on {
			return false
		}
	}
	return len(m) > 0
}

func insertKey(t *testing.T, deps *appdeps.Dependencies, id, tenant, user string) string {
	t.Helper()
	raw := "zak_test_" + id
	sum := sha256.Sum256([]byte(raw))
	var owner any
	if user != "" {
		owner = user
	}
	if _, err := deps.DB.Exec(`INSERT INTO api_keys(id,tenant_id,user_id,name,key_prefix,key_hash,scopes,created_at) VALUES(?,?,?,?,?,?,'["*"]','2026-01-01')`, id, tenant, owner, id, raw[:12], hex.EncodeToString(sum[:])); err != nil {
		t.Fatal(err)
	}
	return raw
}

// API keys hold what their creator holds now (their scopes are checked at
// each call site on top of this).
func TestAPIKeyPermissionsFollowTheCreator(t *testing.T) {
	deps := testDeps(t)
	r := chi.NewRouter()
	identity.RegisterRoutes(r, deps)
	owner := setupUser(t, r, "key-owner@example.com", "Key Team")
	inviteMember(t, r, owner, "key-member@example.com")
	var tenant, ownerID, memberID string
	if err := deps.DB.QueryRow(`SELECT m.tenant_id,m.user_id FROM tenant_memberships m JOIN users u ON u.id=m.user_id WHERE u.email='key-owner@example.com'`).Scan(&tenant, &ownerID); err != nil {
		t.Fatal(err)
	}
	if err := deps.DB.QueryRow(`SELECT id FROM users WHERE email='key-member@example.com'`).Scan(&memberID); err != nil {
		t.Fatal(err)
	}
	auth := func(raw string) httpx.Principal {
		t.Helper()
		p, err := httpx.AuthenticateToken(context.Background(), deps, raw)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	ownerKey := insertKey(t, deps, "k-owner", tenant, ownerID)
	memberKey := insertKey(t, deps, "k-member", tenant, memberID)
	legacyKey := insertKey(t, deps, "k-legacy", tenant, "")
	if p := auth(ownerKey); p.Permissions != perm.All || p.Role != "api_key" {
		t.Fatalf("owner key: %v", p.Permissions.Map())
	}
	if p := auth(memberKey); p.Permissions != perm.CatalogDefaults() {
		t.Fatalf("member key: %v", p.Permissions.Map())
	}
	if p := auth(legacyKey); p.Permissions != perm.CatalogDefaults() {
		t.Fatalf("key without a creator should act with member defaults: %v", p.Permissions.Map())
	}
	if _, err := deps.DB.Exec(`UPDATE tenant_memberships SET permission_overrides_json='{"agents.manage":"deny"}' WHERE user_id=?`, memberID); err != nil {
		t.Fatal(err)
	}
	if p := auth(memberKey); p.Can(perm.AgentsManage) {
		t.Fatal("member key kept a permission its creator lost")
	}
	if _, err := deps.DB.Exec(`UPDATE tenant_memberships SET status='removed' WHERE user_id=?`, memberID); err != nil {
		t.Fatal(err)
	}
	if p := auth(memberKey); p.Permissions != 0 {
		t.Fatalf("key of a removed member still holds %v", p.Permissions.Map())
	}

}

func insertAgentKey(t *testing.T, deps *appdeps.Dependencies, id, tenant, user, agent, scopes string) string {
	t.Helper()
	raw := "zak_test_" + id
	sum := sha256.Sum256([]byte(raw))
	if _, err := deps.DB.Exec(`INSERT INTO api_keys(id,tenant_id,user_id,agent_id,space_id,name,key_prefix,key_hash,scopes,created_at) VALUES(?,?,?,?,(SELECT space_id FROM agents WHERE id=?),?,?,?,?,'2026-01-01')`, id, tenant, user, agent, agent, id, raw[:12], hex.EncodeToString(sum[:]), scopes); err != nil {
		t.Fatal(err)
	}
	return raw
}

// Keys bound to an Agent act in the Agent permission group: the team's Agent
// defaults plus that Agent's overrides, never their creator's permissions.
func TestAgentKeysUseTheAgentGroup(t *testing.T) {
	deps := testDeps(t)
	r := chi.NewRouter()
	identity.RegisterRoutes(r, deps)
	owner := setupUser(t, r, "agent-owner@example.com", "Agent Team")
	member := inviteMember(t, r, owner, "agent-member@example.com")
	var tenant, ownerID string
	if err := deps.DB.QueryRow(`SELECT m.tenant_id,m.user_id FROM tenant_memberships m JOIN users u ON u.id=m.user_id WHERE u.email='agent-owner@example.com'`).Scan(&tenant, &ownerID); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO spaces(id,tenant_id,name,slug,created_at,updated_at) VALUES('sp','` + tenant + `','S','sp','2026-01-01','2026-01-01')`,
		`INSERT INTO agents(id,tenant_id,space_id,name,slug,description,config_json,created_at,updated_at) VALUES('ag1','` + tenant + `','sp','A1','a1','','{}','2026-01-01','2026-01-01')`,
		`INSERT INTO agents(id,tenant_id,space_id,name,slug,description,config_json,created_at,updated_at) VALUES('ag2','` + tenant + `','sp','A2','a2','','{}','2026-01-01','2026-01-01')`,
	} {
		if _, err := deps.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	auth := func(raw string) httpx.Principal {
		t.Helper()
		p, err := httpx.AuthenticateToken(context.Background(), deps, raw)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	// Created by the owner, yet it holds the Agent defaults, not everything.
	key1 := insertAgentKey(t, deps, "k-ag1", tenant, ownerID, "ag1", `["*"]`)
	key2 := insertAgentKey(t, deps, "k-ag2", tenant, ownerID, "ag2", `["*"]`)
	if p := auth(key1); p.Permissions != perm.CatalogAgentDefaults() || p.Can(perm.APIKeysManage) || p.Can(perm.DevicesManage) || !p.Can(perm.AgentsManage) {
		t.Fatalf("Agent key followed its creator: %v", p.Permissions.Map())
	}

	// The catalog and Agent defaults.
	catalog := call(t, r, http.MethodGet, "/api/tenant/permissions", nil, owner)
	var cat struct {
		Catalog       []perm.Definition `json:"catalog"`
		AgentDefaults map[string]bool   `json:"agentDefaults"`
	}
	decode(t, catalog, &cat)
	for _, d := range cat.Catalog {
		if d.DefaultForAgents != (d.DefaultForMembers && d.Key != perm.APIKeysManage) || cat.AgentDefaults[d.Key] != d.DefaultForAgents {
			t.Fatalf("Agent default for %s: %#v %v", d.Key, d, cat.AgentDefaults)
		}
	}
	if rr := call(t, r, http.MethodPut, "/api/tenant/permissions/agent-defaults", map[string]any{"permissions": map[string]bool{perm.UsageView: true}}, member); rr.Code != http.StatusForbidden {
		t.Fatalf("member changed Agent defaults: %d", rr.Code)
	}
	if rr := call(t, r, http.MethodPut, "/api/tenant/permissions/agent-defaults", map[string]any{"permissions": map[string]bool{"x.y": true}}, owner); rr.Code != http.StatusBadRequest {
		t.Fatalf("unknown key accepted: %d", rr.Code)
	}
	put := call(t, r, http.MethodPut, "/api/tenant/permissions/agent-defaults", map[string]any{"permissions": map[string]bool{perm.UsageView: true, perm.ModelsManage: false}}, owner)
	var defaults struct {
		AgentDefaults map[string]bool `json:"agentDefaults"`
	}
	decode(t, put, &defaults)
	if put.Code != 200 || !defaults.AgentDefaults[perm.UsageView] || defaults.AgentDefaults[perm.ModelsManage] {
		t.Fatalf("Agent defaults update: %d %s", put.Code, put.Body.String())
	}
	if p := auth(key1); !p.Can(perm.UsageView) || p.Can(perm.ModelsManage) {
		t.Fatalf("Agent key missed the new Agent defaults: %v", p.Permissions.Map())
	}
	if got := myPermissions(t, r, member); got.Permissions[perm.UsageView] || !got.Permissions[perm.ModelsManage] {
		t.Fatalf("Agent defaults leaked into member permissions: %v", got.Permissions)
	}

	// Per-Agent overrides: anyone who can see the Agent reads; admins write.
	type agentBody struct {
		Permissions map[string]bool   `json:"permissions"`
		Overrides   map[string]string `json:"overrides"`
	}
	read := call(t, r, http.MethodGet, "/api/agents/ag1/permissions", nil, member)
	var got agentBody
	decode(t, read, &got)
	if read.Code != 200 || got.Overrides == nil || got.Permissions[perm.APIKeysManage] {
		t.Fatalf("member read: %d %s", read.Code, read.Body.String())
	}
	if rr := call(t, r, http.MethodPut, "/api/agents/ag1/permissions", map[string]any{"overrides": map[string]any{perm.DevicesManage: "allow"}}, member); rr.Code != http.StatusForbidden {
		t.Fatalf("member changed Agent overrides: %d", rr.Code)
	}
	if rr := call(t, r, http.MethodGet, "/api/agents/ag1/permissions", nil, key2); rr.Code != http.StatusNotFound {
		t.Fatalf("another Agent's key read ag1: %d", rr.Code)
	}
	if rr := call(t, r, http.MethodGet, "/api/agents/missing/permissions", nil, owner); rr.Code != http.StatusNotFound {
		t.Fatalf("missing Agent: %d", rr.Code)
	}
	for _, bad := range []map[string]any{{"x.y": "allow"}, {perm.AuditView: "maybe"}} {
		if rr := call(t, r, http.MethodPut, "/api/agents/ag1/permissions", map[string]any{"overrides": bad}, owner); rr.Code != http.StatusBadRequest {
			t.Fatalf("bad override %v: %d", bad, rr.Code)
		}
	}
	set := call(t, r, http.MethodPut, "/api/agents/ag1/permissions", map[string]any{"overrides": map[string]any{perm.DevicesManage: "allow", perm.AgentsManage: "deny"}}, owner)
	got = agentBody{}
	decode(t, set, &got)
	if set.Code != 200 || !got.Permissions[perm.DevicesManage] || got.Permissions[perm.AgentsManage] || got.Overrides[perm.AgentsManage] != "deny" {
		t.Fatalf("set Agent overrides: %d %s", set.Code, set.Body.String())
	}
	if p := auth(key1); !p.Can(perm.DevicesManage) || p.Can(perm.AgentsManage) {
		t.Fatalf("Agent key missed its overrides: %v", p.Permissions.Map())
	}
	if p := auth(key2); p.Can(perm.DevicesManage) || !p.Can(perm.AgentsManage) {
		t.Fatalf("overrides of ag1 reached ag2's key: %v", p.Permissions.Map())
	}
	// The creator losing everything does not change the Agent key.
	if _, err := deps.DB.Exec(`UPDATE tenant_memberships SET status='removed' WHERE user_id=?`, ownerID); err != nil {
		t.Fatal(err)
	}
	if p := auth(key1); !p.Can(perm.DevicesManage) {
		t.Fatal("Agent key depended on its creator's membership")
	}
	if _, err := deps.DB.Exec(`UPDATE tenant_memberships SET status='active' WHERE user_id=?`, ownerID); err != nil {
		t.Fatal(err)
	}
	reset := call(t, r, http.MethodPut, "/api/agents/ag1/permissions", map[string]any{"overrides": map[string]any{perm.DevicesManage: nil, perm.AgentsManage: nil}}, owner)
	got = agentBody{}
	decode(t, reset, &got)
	if len(got.Overrides) != 0 || got.Permissions[perm.DevicesManage] || !got.Permissions[perm.AgentsManage] {
		t.Fatalf("null did not restore the Agent defaults: %s", reset.Body.String())
	}
	// A deleted Agent's keys hold nothing.
	if _, err := deps.DB.Exec(`DELETE FROM agents WHERE id='ag2'`); err == nil {
		if p, err := httpx.AuthenticateToken(context.Background(), deps, key2); err == nil && p.Permissions != 0 {
			t.Fatalf("key of a deleted Agent holds %v", p.Permissions.Map())
		}
	}

	// Audit rows: one Agent defaults change and two Agent override changes (set, reset).
	var defaultsRows, overrideRows int
	_ = deps.DB.QueryRow(`SELECT COUNT(*) FROM security_audit_logs WHERE action='tenant.permissions.agent_defaults_updated' AND detail_json LIKE '%"before"%' AND detail_json LIKE '%"after"%'`).Scan(&defaultsRows)
	_ = deps.DB.QueryRow(`SELECT COUNT(*) FROM security_audit_logs WHERE action='agent.permissions_updated' AND target_id='ag1' AND detail_json LIKE '%"before"%'`).Scan(&overrideRows)
	if defaultsRows != 1 || overrideRows != 2 {
		t.Fatalf("audit rows: defaults=%d overrides=%d", defaultsRows, overrideRows)
	}
}
