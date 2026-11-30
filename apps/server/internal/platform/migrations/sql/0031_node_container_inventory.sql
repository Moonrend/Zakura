CREATE INDEX IF NOT EXISTS managed_containers_tenant_node_created ON managed_containers(tenant_id, runtime_node_id, created_at DESC, id);
