CREATE TABLE IF NOT EXISTS tenant_skills (
  id TEXT PRIMARY KEY,
  tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  skill_id TEXT NOT NULL REFERENCES skills(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  version TEXT,
  revision TEXT NOT NULL,
  files_json TEXT NOT NULL DEFAULT '[]',
  auto_update BOOLEAN NOT NULL DEFAULT TRUE,
  enabled BOOLEAN NOT NULL DEFAULT TRUE,
  status TEXT NOT NULL DEFAULT 'installed',
  error TEXT,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  UNIQUE (tenant_id, name)
);
-- statement-breakpoint
CREATE INDEX IF NOT EXISTS tenant_skills_owner ON tenant_skills(tenant_id);
-- statement-breakpoint
CREATE INDEX IF NOT EXISTS tenant_skills_package ON tenant_skills(skill_id);
-- statement-breakpoint
DROP TABLE IF EXISTS agent_skills;
-- statement-breakpoint
CREATE TABLE IF NOT EXISTS agent_skills (
  id TEXT PRIMARY KEY,
  tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  space_id TEXT NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
  agent_id TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
  skill_id TEXT NOT NULL REFERENCES skills(id) ON DELETE RESTRICT,
  name TEXT NOT NULL,
  version TEXT,
  revision TEXT NOT NULL,
  files_json TEXT NOT NULL DEFAULT '[]',
  path TEXT NOT NULL,
  auto_update BOOLEAN NOT NULL DEFAULT TRUE,
  enabled BOOLEAN NOT NULL DEFAULT TRUE,
  status TEXT NOT NULL DEFAULT 'installed',
  error TEXT,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  UNIQUE (agent_id, name)
);
-- statement-breakpoint
CREATE INDEX IF NOT EXISTS agent_skills_owner ON agent_skills(tenant_id, agent_id);
-- statement-breakpoint
CREATE INDEX IF NOT EXISTS agent_skills_space ON agent_skills(tenant_id, space_id);
-- statement-breakpoint
CREATE INDEX IF NOT EXISTS agent_skills_package ON agent_skills(skill_id);
-- statement-breakpoint
CREATE TABLE IF NOT EXISTS scoped_plugin_overrides (
  id TEXT PRIMARY KEY,
  tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  plugin_kind TEXT NOT NULL,
  plugin_id TEXT NOT NULL,
  scope_kind TEXT NOT NULL,
  scope_id TEXT NOT NULL,
  enabled BOOLEAN NOT NULL DEFAULT TRUE,
  updated_at TEXT NOT NULL,
  UNIQUE (plugin_kind, plugin_id, scope_kind, scope_id)
);
-- statement-breakpoint
CREATE INDEX IF NOT EXISTS scoped_plugin_overrides_lookup
  ON scoped_plugin_overrides(tenant_id, plugin_kind, scope_kind, scope_id);
-- statement-breakpoint
ALTER TABLE component_instances ADD COLUMN install_scope TEXT NOT NULL DEFAULT 'space';
-- statement-breakpoint
ALTER TABLE component_instances ADD COLUMN owner_space_id TEXT;
-- statement-breakpoint
ALTER TABLE component_instances ADD COLUMN owner_agent_id TEXT;
-- statement-breakpoint
CREATE INDEX IF NOT EXISTS component_instances_scope_idx
  ON component_instances(tenant_id, component_type, install_scope);
-- statement-breakpoint
CREATE INDEX IF NOT EXISTS component_instances_owner_space_idx
  ON component_instances(tenant_id, owner_space_id);
-- statement-breakpoint
CREATE INDEX IF NOT EXISTS component_instances_owner_agent_idx
  ON component_instances(tenant_id, owner_agent_id);
-- statement-breakpoint
UPDATE component_instances
SET install_scope = 'agent',
    owner_agent_id = agent_id,
    owner_space_id = COALESCE(owner_space_id, (SELECT a.space_id FROM agents a WHERE a.id = component_instances.agent_id))
WHERE component_type = 'mcp' AND agent_id IS NOT NULL AND agent_id <> '';
-- statement-breakpoint
UPDATE component_instances
SET install_scope = 'tenant'
WHERE component_type = 'mcp'
  AND (agent_id IS NULL OR agent_id = '')
  AND (SELECT COUNT(DISTINCT b.space_id) FROM agent_bindings b WHERE b.instance_id = component_instances.id AND b.agent_id IS NULL) > 1;
-- statement-breakpoint
UPDATE component_instances
SET owner_space_id = (
  SELECT b.space_id
  FROM agent_bindings b
  WHERE b.instance_id = component_instances.id AND b.agent_id IS NULL
  ORDER BY b.created_at
  LIMIT 1
)
WHERE component_type = 'mcp' AND owner_space_id IS NULL;
