CREATE TABLE IF NOT EXISTS computer_workspace_shared_leases (
  token TEXT PRIMARY KEY,
  space_id TEXT NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
  tenant_id TEXT NOT NULL,
  operation TEXT NOT NULL,
  expires_at BIGINT NOT NULL,
  intent_json TEXT NOT NULL DEFAULT '{}',
  updated_at BIGINT NOT NULL,
  workspace_instance_id TEXT,
  workspace_generation BIGINT NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS computer_workspace_shared_leases_space
  ON computer_workspace_shared_leases(tenant_id, space_id);
CREATE INDEX IF NOT EXISTS computer_workspace_shared_leases_expiry
  ON computer_workspace_shared_leases(expires_at);
