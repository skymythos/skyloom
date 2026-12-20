CREATE TABLE IF NOT EXISTS knowledge_control.recall_evidence (
    id text PRIMARY KEY,
    task_id text NOT NULL,
    subject_id text NOT NULL,
    organization_id text NOT NULL,
    workspace_id text NOT NULL,
    query text NOT NULL,
    authorized_knowledge_base_ids jsonb NOT NULL,
    index_versions jsonb NOT NULL,
    hit_references jsonb NOT NULL,
    hit_count integer NOT NULL CHECK (hit_count >= 0),
    queried_at timestamptz NOT NULL
);

CREATE INDEX IF NOT EXISTS recall_evidence_task_time_idx
    ON knowledge_control.recall_evidence(task_id, queried_at DESC);
