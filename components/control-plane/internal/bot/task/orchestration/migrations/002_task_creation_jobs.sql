CREATE TABLE IF NOT EXISTS task_creation_jobs (
    run_id text PRIMARY KEY,
    task_id text NOT NULL UNIQUE REFERENCES task_orchestration_records(task_id) ON DELETE CASCADE,
    workspace_id text NOT NULL,
    created_by_user_id text NOT NULL,
    idempotency_key text NOT NULL,
    request_sha256 text NOT NULL CHECK (request_sha256 ~ '^[0-9a-f]{64}$'),
    state text NOT NULL CHECK (state IN ('queued', 'leased', 'succeeded', 'failed')),
    step text NOT NULL,
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    available_at timestamptz NOT NULL DEFAULT now(),
    lease_owner text,
    lease_token text,
    lease_until timestamptz,
    checkpoint jsonb NOT NULL DEFAULT '{}'::jsonb,
    failure_code text NOT NULL DEFAULT '',
    failure_message text NOT NULL DEFAULT '',
    accepted_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz,
    CONSTRAINT task_creation_jobs_idempotency_unique UNIQUE (workspace_id, created_by_user_id, idempotency_key),
    CONSTRAINT task_creation_jobs_lease_shape CHECK (
        (state = 'leased' AND lease_owner IS NOT NULL AND lease_token IS NOT NULL AND lease_until IS NOT NULL)
        OR
        (state <> 'leased' AND lease_owner IS NULL AND lease_token IS NULL AND lease_until IS NULL)
    ),
    CONSTRAINT task_creation_jobs_terminal_shape CHECK (
        (state IN ('succeeded', 'failed') AND completed_at IS NOT NULL)
        OR
        (state IN ('queued', 'leased') AND completed_at IS NULL)
    )
);

CREATE INDEX IF NOT EXISTS task_creation_jobs_claim_idx
    ON task_creation_jobs (available_at, accepted_at, run_id)
    WHERE state IN ('queued', 'leased');

CREATE INDEX IF NOT EXISTS task_creation_jobs_task_idx
    ON task_creation_jobs (task_id);
