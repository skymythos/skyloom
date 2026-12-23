CREATE TABLE IF NOT EXISTS sandbox_diagnostic_receipts (
    id text PRIMARY KEY,
    scope jsonb NOT NULL,
    scope_digest text NOT NULL,
    user_id text NOT NULL,
    workspace_id text NOT NULL,
    conversation_id text NOT NULL,
    turn_id text NOT NULL,
    delegation_id text NOT NULL,
    context_id text NOT NULL,
    execution_id text NOT NULL,
    phase text NOT NULL CHECK (phase IN ('accepted', 'terminal')),
    digest text NOT NULL,
    body_ref text NOT NULL,
    state text NOT NULL CHECK (state IN ('accepted','completed','failed','canceled','interrupted','revoked')),
    ready boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    learning_state text NOT NULL CHECK (learning_state IN ('none','pending','leased','completed','skipped')),
    lease_token text NOT NULL DEFAULT '',
    lease_until timestamptz,
    UNIQUE (scope_digest,execution_id,phase)
);
CREATE INDEX IF NOT EXISTS sandbox_diagnostic_receipts_origin
    ON sandbox_diagnostic_receipts(user_id,workspace_id,conversation_id,turn_id,delegation_id);
CREATE INDEX IF NOT EXISTS sandbox_diagnostic_receipts_learning
    ON sandbox_diagnostic_receipts(learning_state,lease_until,created_at) WHERE phase='terminal';
CREATE INDEX IF NOT EXISTS sandbox_diagnostic_receipts_expiry
    ON sandbox_diagnostic_receipts(expires_at);
