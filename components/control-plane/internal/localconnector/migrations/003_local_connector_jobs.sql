CREATE TABLE IF NOT EXISTS local_connector_jobs (
    job_id text PRIMARY KEY,
    user_id uuid NOT NULL,
    workspace_id text NOT NULL DEFAULT '',
    conversation_id text NOT NULL DEFAULT '',
    turn_id text NOT NULL,
    directory_id text NOT NULL,
    command text NOT NULL,
    args_json jsonb NOT NULL DEFAULT '[]'::jsonb,
    args_sha256 text NOT NULL,
    state text NOT NULL,
    exit_code integer NOT NULL DEFAULT 0,
    stdout_tail text NOT NULL DEFAULT '',
    stderr_tail text NOT NULL DEFAULT '',
    error_message text NOT NULL DEFAULT '',
    revision bigint NOT NULL DEFAULT 1,
    lease_until timestamptz NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS local_connector_jobs_user_state_idx
    ON local_connector_jobs(user_id, state, updated_at DESC);

CREATE INDEX IF NOT EXISTS local_connector_jobs_turn_idx
    ON local_connector_jobs(user_id, turn_id, created_at DESC);
