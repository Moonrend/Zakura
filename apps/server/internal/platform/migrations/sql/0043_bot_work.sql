-- One durable receipt per command, including cancellation. A worker is a normal
-- session; run_id is assigned atomically with admission of its queue item.
CREATE TABLE IF NOT EXISTS bot_work_requests (
  main_id TEXT NOT NULL REFERENCES cloud_agent_sessions(id) ON DELETE CASCADE,
  request_id TEXT NOT NULL,
  task_id TEXT NOT NULL REFERENCES cloud_agent_sessions(id) ON DELETE CASCADE,
  action TEXT NOT NULL,
  content TEXT NOT NULL,
  source_run_id TEXT,
  result TEXT,
  message_id TEXT NOT NULL UNIQUE,
  run_id TEXT UNIQUE REFERENCES cloud_agent_runs(id) ON DELETE CASCADE,
  created_at TEXT NOT NULL,
  PRIMARY KEY(main_id,request_id)
);
-- statement-breakpoint
CREATE INDEX IF NOT EXISTS bot_work_task_idx ON bot_work_requests(task_id,main_id);
