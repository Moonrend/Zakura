// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import "testing"

func TestTenantContainerPolicy(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	for _, node := range []string{"private", "shared", "shared-other"} {
		if err := d.Gorm.Exec(`INSERT INTO runtime_nodes(id,tenant_id,name,slug,kind,status,storage_root,is_shared,created_at,updated_at) VALUES(?,'tenant',?,?,'server','online','/srv/zakura',?,'now','now')`, node, node, node, node != "private").Error; err != nil {
			t.Fatal(err)
		}
	}
	s := &runnerSession{hub: newRunnerHub(d)}
	spec := map[string]any{"network": "bridge", "labels": map[string]string{"com.zakura.platform-service": "spoof"}}
	t.Setenv("ZAKURA_ISOLATED_EGRESS_NODES", "shared-other, another")
	for node, want := range map[string]string{"private": "bridge", "shared": "zakura-public-v1", "shared-other": "zakura-isolated-egress"} {
		s.nodeID = node
		got, err := s.tenantContainerParams(t.Context(), "docker.create", spec)
		if err != nil || got.(map[string]any)["network"] != want || spec["network"] != "bridge" {
			t.Fatalf("%s: %v %v", node, got, err)
		}
		if _, err = s.tenantContainerParams(t.Context(), "docker.run", spec); (err == nil) != (node == "private") {
			t.Fatalf("%s replacement policy: %v", node, err)
		}
	}
	s.nodeID = "private"
	if err := d.Gorm.Exec(`UPDATE runtime_nodes SET kind='computer' WHERE id='private'`).Error; err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"docker.create", "docker.run"} {
		if _, err := s.tenantContainerParams(t.Context(), method, spec); err == nil {
			t.Fatal("direct node accepted", method)
		}
	}
	s.nodeID = "missing"
	if _, err := s.tenantContainerParams(t.Context(), "docker.create", spec); err == nil {
		t.Fatal("missing node must fail closed")
	}
}
