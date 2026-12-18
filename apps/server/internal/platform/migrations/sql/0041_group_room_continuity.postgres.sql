ALTER TABLE bot_groups ADD COLUMN IF NOT EXISTS context_summary TEXT NOT NULL DEFAULT '';
-- statement-breakpoint
ALTER TABLE bot_groups ADD COLUMN IF NOT EXISTS summary_seq BIGINT NOT NULL DEFAULT 0;
-- statement-breakpoint
ALTER TABLE bot_group_member_cursors ADD COLUMN IF NOT EXISTS last_observed_seq BIGINT NOT NULL DEFAULT 0;
-- statement-breakpoint
CREATE TABLE IF NOT EXISTS bot_user_profiles (
  tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  agent_id TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
  user_id TEXT NOT NULL,
  user_name TEXT NOT NULL DEFAULT '',
  profile_summary TEXT NOT NULL DEFAULT '',
  interaction_count INTEGER NOT NULL DEFAULT 0,
  last_dm_at TEXT,
  last_group_id TEXT,
  last_group_at TEXT,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (tenant_id, agent_id, user_id)
);
-- statement-breakpoint
CREATE INDEX IF NOT EXISTS bot_user_profiles_user_idx ON bot_user_profiles(tenant_id, user_id, updated_at);
