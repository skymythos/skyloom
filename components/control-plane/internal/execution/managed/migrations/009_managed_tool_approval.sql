ALTER TABLE managed_runs
    ADD COLUMN IF NOT EXISTS approval_grant_json JSONB;

CREATE INDEX IF NOT EXISTS managed_runs_approval_session_idx
    ON managed_runs (workspace_id, (spec_json #>> '{workspaceScope,userId}'))
    WHERE domain = 'session' AND state = 'running' AND approval_grant_json IS NOT NULL;
