CREATE TABLE IF NOT EXISTS observability_runs (
  run_id TEXT PRIMARY KEY,
  task_id TEXT NOT NULL UNIQUE,
  workspace_id TEXT NOT NULL,
  started_at TIMESTAMPTZ NOT NULL,
  index_expires_at TIMESTAMPTZ NOT NULL,
  payload JSONB NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS observability_runs_workspace_started_idx
  ON observability_runs (workspace_id, started_at DESC);
