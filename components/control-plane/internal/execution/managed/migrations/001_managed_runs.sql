CREATE TABLE IF NOT EXISTS managed_runs (
    workspace_id TEXT NOT NULL,
    run_id TEXT NOT NULL,
    domain TEXT NOT NULL,
    cluster_id TEXT NOT NULL,
    state TEXT NOT NULL,
    lease_owner TEXT NOT NULL DEFAULT '',
    lease_until TIMESTAMPTZ,
    writer_epoch BIGINT NOT NULL DEFAULT 1,
    sandbox_id TEXT NOT NULL DEFAULT '',
    acp_session_id TEXT NOT NULL DEFAULT '',
    shim_pid BIGINT NOT NULL DEFAULT 0,
    cursor_seq BIGINT NOT NULL DEFAULT 0,
    dag_checkpoint JSONB NOT NULL DEFAULT '{}'::jsonb,
    spec_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    result_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    error_message TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (workspace_id, run_id)
);

CREATE INDEX IF NOT EXISTS managed_runs_claim_idx
    ON managed_runs (state, lease_until, created_at);

CREATE TABLE IF NOT EXISTS run_transcript_segments (
    workspace_id TEXT NOT NULL,
    run_id TEXT NOT NULL,
    node_id TEXT NOT NULL,
    attempt INTEGER NOT NULL,
    segment_index INTEGER NOT NULL,
    first_seq BIGINT NOT NULL,
    last_seq BIGINT NOT NULL,
    object_key TEXT NOT NULL,
    byte_length BIGINT NOT NULL,
    uncompressed_bytes BIGINT NOT NULL,
    sha256_hex TEXT NOT NULL,
    writer_epoch BIGINT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (workspace_id, run_id, node_id, attempt, segment_index)
);

CREATE TABLE IF NOT EXISTS managed_run_invocations (
    workspace_id TEXT NOT NULL,
    parent_run_id TEXT NOT NULL,
    node_id TEXT NOT NULL,
    attempt INTEGER NOT NULL,
    idempotency_key TEXT NOT NULL UNIQUE,
    child_task_id TEXT NOT NULL,
    state TEXT NOT NULL,
    result_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (workspace_id, parent_run_id, node_id, attempt)
);

CREATE INDEX IF NOT EXISTS managed_run_invocations_child_idx
    ON managed_run_invocations (child_task_id);
