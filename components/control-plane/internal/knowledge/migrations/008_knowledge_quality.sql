CREATE TABLE IF NOT EXISTS knowledge_control.quality_events (
 id text PRIMARY KEY,
 workspace_id text NOT NULL,
 task_id text NOT NULL,
 flow_id text NOT NULL DEFAULT '',
 evidence_id text NOT NULL DEFAULT '',
 subject_id text NOT NULL,
 occurred_at timestamptz NOT NULL,
 payload jsonb NOT NULL,
 exported_at timestamptz
);
CREATE INDEX IF NOT EXISTS quality_events_workspace_time ON knowledge_control.quality_events(workspace_id,occurred_at DESC);
CREATE INDEX IF NOT EXISTS quality_events_task ON knowledge_control.quality_events(task_id,occurred_at DESC);
CREATE INDEX IF NOT EXISTS quality_events_pending ON knowledge_control.quality_events(occurred_at) WHERE exported_at IS NULL;
CREATE TABLE IF NOT EXISTS knowledge_control.quality_policies (
 workspace_id text PRIMARY KEY,
 revision bigint NOT NULL,
 payload jsonb NOT NULL
);

ALTER TABLE knowledge_control.recall_evidence ADD COLUMN IF NOT EXISTS query_limit integer NOT NULL DEFAULT 0;
