-- A task owns exactly one ACP session/run. The wake receipt is claimed in
-- the transaction creating the next turn of the originating conversation.
CREATE TABLE acp_tasks (
    id TEXT PRIMARY KEY REFERENCES cloud_agent_sessions(id) ON DELETE CASCADE,
    tenant_id TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    user_id TEXT NOT NULL,
    actor_session_id TEXT NOT NULL DEFAULT '',
    parent_id TEXT NOT NULL REFERENCES cloud_agent_sessions(id) ON DELETE CASCADE,
    source_run TEXT NOT NULL,
    source_message TEXT NOT NULL,
    call_id TEXT NOT NULL,
    run_id TEXT NOT NULL UNIQUE REFERENCES cloud_agent_runs(id) ON DELETE CASCADE,
    retry_of TEXT UNIQUE,
    attempt INTEGER NOT NULL,
    instruction TEXT NOT NULL,
    target TEXT NOT NULL,
    options TEXT NOT NULL,
    status TEXT NOT NULL,
    dispatched INTEGER NOT NULL DEFAULT 0,
    result TEXT NOT NULL DEFAULT '',
    error TEXT NOT NULL DEFAULT '',
    wake_run TEXT,
    created_at TEXT NOT NULL,
    UNIQUE(parent_id, source_run, call_id)
);
CREATE INDEX acp_tasks_pending ON acp_tasks(status, wake_run, created_at);
CREATE INDEX acp_tasks_origin ON acp_tasks(parent_id, source_message);
