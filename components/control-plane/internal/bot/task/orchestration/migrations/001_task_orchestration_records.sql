CREATE TABLE IF NOT EXISTS task_orchestration_records (
    task_id text PRIMARY KEY,
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    sandbox_id text NOT NULL UNIQUE,
    revision bigint NOT NULL CHECK (revision > 0),
    status text NOT NULL CHECK (status IN ('active', 'lost', 'deleting', 'archived')),
    runtime_generation integer NOT NULL CHECK (runtime_generation > 0),
    active_execution_generation integer NOT NULL CHECK (active_execution_generation > 0),
    payload jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS task_orchestration_records_workspace_idx
    ON task_orchestration_records (workspace_id, created_at DESC, task_id DESC);
