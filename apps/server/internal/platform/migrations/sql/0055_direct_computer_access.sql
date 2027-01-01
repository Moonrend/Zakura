-- A connected private computer is available to every Space in its tenant by
-- default. Store only exceptions, including those made before first use.
CREATE TABLE direct_computer_exclusions (
    tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    space_id TEXT NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    node_id TEXT NOT NULL REFERENCES runtime_nodes(id) ON DELETE CASCADE,
    PRIMARY KEY (tenant_id, space_id, node_id)
);
-- statement-breakpoint
CREATE INDEX idx_direct_computer_node ON direct_computer_exclusions(tenant_id,node_id);
