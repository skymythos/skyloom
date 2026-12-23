CREATE TABLE IF NOT EXISTS task_memory_contribution_outbox (
    id text PRIMARY KEY,
    task_id text NOT NULL,
    workspace_id text NOT NULL,
    user_id uuid NOT NULL,
    flow_id text NOT NULL,
    execution_generation integer NOT NULL CHECK (execution_generation > 0),
    payload jsonb NOT NULL,
    state text NOT NULL CHECK (state IN ('pending','leased','succeeded','dead')),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    available_at timestamptz NOT NULL,
    lease_owner text NULL,
    lease_until timestamptz NULL,
    last_error text NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    UNIQUE(task_id, execution_generation)
);

CREATE INDEX IF NOT EXISTS task_memory_contribution_claim_idx
    ON task_memory_contribution_outbox(state, available_at, lease_until, created_at);
