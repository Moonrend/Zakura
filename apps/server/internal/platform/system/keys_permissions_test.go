package system

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
)

func TestAPIKeysFollowApikeysManage(t *testing.T) {
	d, h := systemTestDeps(t)
	owner := httpx.Principal{UserID: "u-owner", TenantID: "t1", Role: "owner"}
	member := httpx.Principal{UserID: "u-member", TenantID: "t1", Role: "member", Permissions: perm.CatalogDefaults()}
	denied := member
	denied.Permissions = perm.Effective("member", false, "", `{"apikeys.manage":"deny"}`)

	create := func(p httpx.Principal, name string) map[string]any {
		t.Helper()
		rr := callWithPrincipal(t, h.createKey, http.MethodPost, "/api/api-keys", map[string]any{"name": name}, p, nil)
		if rr.Code != http.StatusCreated {
			t.Fatalf("create %s: %d %s", name, rr.Code, rr.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return out
	}
	list := func(p httpx.Principal) []string {
		t.Helper()
		rr := callWithPrincipal(t, h.listKeys, http.MethodGet, "/api/api-keys", nil, p, nil)
		if rr.Code != http.StatusOK {
			t.Fatalf("list: %d %s", rr.Code, rr.Body.String())
		}
		var out []map[string]any
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		names := []string{}
		for _, k := range out {
			names = append(names, k["name"].(string))
		}
		return names
	}
	create(owner, "owner-key")
	mine := create(member, "member-key")

	// Members see and revoke only their own keys; admins see everyone's.
	if got := list(member); len(got) != 1 || got[0] != "member-key" {
		t.Fatalf("member sees %v", got)
	}
	if got := list(owner); len(got) != 2 {
		t.Fatalf("owner sees %v", got)
	}
	var ownerKeyID string
	_ = d.DB.QueryRow(`SELECT id FROM api_keys WHERE name='owner-key'`).Scan(&ownerKeyID)
	_ = callWithPrincipal(t, h.deleteKey, http.MethodDelete, "/api/api-keys/"+ownerKeyID, nil, member, map[string]string{"id": ownerKeyID})
	var revoked int
	if err := d.DB.QueryRow(`SELECT COUNT(*) FROM api_keys WHERE id=? AND revoked_at IS NOT NULL`, ownerKeyID).Scan(&revoked); err != nil || revoked != 0 {
		t.Fatalf("member revoked the owner's key (%d, %v)", revoked, err)
	}

	// Without apikeys.manage the answer has the permission_denied shape.
	rr := callWithPrincipal(t, h.listKeys, http.MethodGet, "/api/api-keys", nil, denied, nil)
	var body map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &body)
	if rr.Code != http.StatusForbidden || body["code"] != "permission_denied" || body["permission"] != perm.APIKeysManage {
		t.Fatalf("denied member: %d %s", rr.Code, rr.Body.String())
	}

	// A key made with the member's key belongs to the member, not to nobody.
	parent := httpx.Principal{UserID: "api-key", TenantID: "t1", Role: "api_key", APIKey: true, APIKeyID: mine["id"].(string), APIKeyScopes: `["*"]`, Permissions: perm.CatalogDefaults()}
	child := create(parent, "child-key")
	var childOwner string
	if err := d.DB.QueryRow(`SELECT COALESCE(user_id,'') FROM api_keys WHERE id=?`, child["id"]).Scan(&childOwner); err != nil || childOwner != "u-member" {
		t.Fatalf("child key owner %q err=%v, want u-member", childOwner, err)
	}
	if got := list(parent); len(got) != 2 {
		t.Fatalf("member key sees %v, want the member's two keys", got)
	}
}
