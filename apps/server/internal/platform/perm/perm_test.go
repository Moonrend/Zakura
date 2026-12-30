package perm

import "testing"

func TestCatalogDefaultsForMembers(t *testing.T) {
	s := Effective("member", false, "", "")
	for _, key := range []string{AgentsManage, PluginsManage, ModelsManage, SpacesManage, ComputersManage, AutomationsManage, APIKeysManage} {
		if !s.Has(key) {
			t.Errorf("members should hold %s by default", key)
		}
	}
	for _, key := range []string{SpacesDelete, DevicesManage, NetworkManage, UsageView, AuditView, ApprovalsManage} {
		if s.Has(key) {
			t.Errorf("members should not hold %s by default", key)
		}
	}
}

func TestTenantDefaultsThenOverrides(t *testing.T) {
	defaults := `{"usage.view":true,"agents.manage":false,"not.a.key":true}`
	s := Effective("member", false, defaults, "")
	if !s.Has(UsageView) || s.Has(AgentsManage) {
		t.Fatalf("tenant defaults not applied: %v", s.Map())
	}
	s = Effective("member", false, defaults, `{"agents.manage":"allow","usage.view":"deny","audit.view":"bogus","x.y":"allow"}`)
	if !s.Has(AgentsManage) || s.Has(UsageView) || s.Has(AuditView) {
		t.Fatalf("overrides not applied: %v", s.Map())
	}
	if got := Overrides(`{"audit.view":"bogus","x.y":"allow","network.manage":"deny"}`); len(got) != 1 || got[NetworkManage] != Deny {
		t.Fatalf("unknown keys or values were kept: %v", got)
	}
	if s := Effective("member", false, "not json", "not json"); s != CatalogDefaults() {
		t.Fatalf("malformed storage should fall back to catalog defaults: %v", s.Map())
	}
}

func TestAdminsAlwaysHoldEverything(t *testing.T) {
	deny := `{"agents.manage":"deny","spaces.delete":"deny"}`
	none := `{"agents.manage":false,"plugins.manage":false}`
	for _, c := range []struct {
		role  string
		admin bool
	}{{"owner", false}, {"admin", false}, {"member", true}, {"", true}} {
		if Effective(c.role, c.admin, none, deny) != All {
			t.Errorf("%q platformAdmin=%v does not hold every permission", c.role, c.admin)
		}
	}
	if Effective("", false, "", "") != 0 || Effective("api_key", false, "", "") != 0 {
		t.Fatal("non-member roles must hold nothing")
	}
}

func TestAgentGroupDefaultsAndOverrides(t *testing.T) {
	agent := CatalogAgentDefaults()
	for _, d := range Catalog {
		want := d.DefaultForMembers && d.Key != APIKeysManage
		if d.DefaultForAgents != want || agent.Has(d.Key) != want {
			t.Errorf("%s: defaultForAgents=%v set=%v want %v", d.Key, d.DefaultForAgents, agent.Has(d.Key), want)
		}
	}
	s := EffectiveAgent(`{"usage.view":true,"x.y":true}`, `{"agents.manage":"deny","apikeys.manage":"allow","bad":"allow"}`)
	if !s.Has(UsageView) || s.Has(AgentsManage) || !s.Has(APIKeysManage) {
		t.Fatalf("Agent defaults and overrides: %v", s.Map())
	}
	// Member defaults never leak into the Agent group and vice versa.
	if EffectiveAgent("", "") != CatalogAgentDefaults() || Effective("member", false, "", "") != CatalogDefaults() {
		t.Fatal("groups are not independent")
	}
}
