CREATE TABLE IF NOT EXISTS bot_groups (
  id TEXT PRIMARY KEY,
  tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  space_id TEXT NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  avatar_color TEXT,
  avatar_shape TEXT,
  avatar_url TEXT,
  created_by_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
  last_seq INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
-- statement-breakpoint
CREATE INDEX IF NOT EXISTS bot_groups_space_idx ON bot_groups(tenant_id, space_id, updated_at);
-- statement-breakpoint
CREATE TABLE IF NOT EXISTS bot_group_members (
  group_id TEXT NOT NULL REFERENCES bot_groups(id) ON DELETE CASCADE,
  tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  agent_id TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
  position INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  PRIMARY KEY (group_id, agent_id)
);
-- statement-breakpoint
CREATE INDEX IF NOT EXISTS bot_group_members_agent_idx ON bot_group_members(tenant_id, agent_id);
-- statement-breakpoint
CREATE TABLE IF NOT EXISTS bot_group_events (
  id TEXT PRIMARY KEY,
  group_id TEXT NOT NULL REFERENCES bot_groups(id) ON DELETE CASCADE,
  tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  seq INTEGER NOT NULL,
  type TEXT NOT NULL,
  sender_kind TEXT NOT NULL DEFAULT '',
  sender_id TEXT NOT NULL DEFAULT '',
  sender_name TEXT NOT NULL DEFAULT '',
  message_id TEXT,
  reply_to_message_id TEXT,
  payload_json TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL,
  UNIQUE (group_id, seq)
);
-- statement-breakpoint
CREATE INDEX IF NOT EXISTS bot_group_events_msg_idx ON bot_group_events(group_id, message_id);
-- statement-breakpoint
CREATE INDEX IF NOT EXISTS bot_group_events_tenant_seq_idx ON bot_group_events(tenant_id, group_id, seq);
-- statement-breakpoint
CREATE TABLE IF NOT EXISTS bot_group_member_cursors (
  group_id TEXT NOT NULL REFERENCES bot_groups(id) ON DELETE CASCADE,
  agent_id TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
  tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  session_id TEXT NOT NULL REFERENCES cloud_agent_sessions(id) ON DELETE CASCADE,
  last_seen_seq INTEGER NOT NULL DEFAULT 0,
  last_spoken_seq INTEGER NOT NULL DEFAULT 0,
  consecutive_speaks INTEGER NOT NULL DEFAULT 0,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (group_id, agent_id)
);
-- statement-breakpoint
CREATE TABLE IF NOT EXISTS bot_group_files (
  id TEXT PRIMARY KEY,
  tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  group_id TEXT NOT NULL REFERENCES bot_groups(id) ON DELETE CASCADE,
  uploader_kind TEXT NOT NULL DEFAULT 'user',
  uploader_id TEXT NOT NULL,
  path TEXT NOT NULL,
  name TEXT NOT NULL,
  mime TEXT NOT NULL,
  size INTEGER NOT NULL,
  created_at TEXT NOT NULL
);
-- statement-breakpoint
CREATE TABLE IF NOT EXISTS bot_group_file_contents (
  file_id TEXT PRIMARY KEY REFERENCES bot_group_files(id) ON DELETE CASCADE,
  data BYTEA NOT NULL
);
-- statement-breakpoint
CREATE TABLE IF NOT EXISTS bot_group_reactions (
  id TEXT PRIMARY KEY,
  tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  group_id TEXT NOT NULL REFERENCES bot_groups(id) ON DELETE CASCADE,
  message_id TEXT NOT NULL,
  actor_kind TEXT NOT NULL DEFAULT 'user',
  actor_id TEXT NOT NULL,
  actor_name TEXT NOT NULL DEFAULT '',
  emoji TEXT NOT NULL,
  created_at TEXT NOT NULL,
  UNIQUE (tenant_id, group_id, message_id, actor_kind, actor_id, emoji)
);
-- statement-breakpoint
CREATE INDEX IF NOT EXISTS bot_group_reactions_msg_idx ON bot_group_reactions(tenant_id, group_id, message_id);
-- statement-breakpoint
ALTER TABLE memories ADD COLUMN scope_kind TEXT NOT NULL DEFAULT 'global';
-- statement-breakpoint
ALTER TABLE memories ADD COLUMN scope_id TEXT;
-- statement-breakpoint
ALTER TABLE memories ADD COLUMN recall_count INTEGER NOT NULL DEFAULT 0;
-- statement-breakpoint
ALTER TABLE memories ADD COLUMN last_recalled_at TEXT;
-- statement-breakpoint
CREATE INDEX IF NOT EXISTS memories_recall_lookup_idx ON memories(tenant_id, agent_id, pinned, layer, updated_at);
-- statement-breakpoint
CREATE INDEX IF NOT EXISTS memories_scope_lookup_idx ON memories(tenant_id, agent_id, scope_kind, scope_id);
-- statement-breakpoint
CREATE OR REPLACE FUNCTION zakura_history_text(kind text, payload text) RETURNS text
LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE AS $$
  SELECT CASE kind
    WHEN 'user_message' THEN p->>'content'
    WHEN 'assistant_message' THEN p->>'content'
    WHEN 'bot_message' THEN trim(coalesce(p->>'botName','') || ': ' || coalesce(p->>'content',''))
    WHEN 'tool_call_start' THEN trim(coalesce(p->>'name','') || ' ' || coalesce(p->>'title','') || ' ' || coalesce(p->>'arguments',''))
    WHEN 'tool_call_args' THEN p->>'arguments'
    WHEN 'tool_call_result' THEN trim(coalesce(p->>'name','') || ' ' || coalesce(p->>'resultText','') || ' ' || coalesce(p->>'diffs',''))
    WHEN 'run_error' THEN coalesce(p->>'message',p->>'error')
    WHEN 'context_compacted' THEN p->>'summary'
  END FROM (SELECT payload::jsonb AS p) doc
$$;
