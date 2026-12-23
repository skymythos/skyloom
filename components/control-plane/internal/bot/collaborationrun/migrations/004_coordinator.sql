BEGIN;
SELECT pg_advisory_xact_lock(hashtext('fusion:collaborationrun:migrate'));
CREATE TABLE IF NOT EXISTS collaboration_coordinator_activations (
    ordinal bigserial PRIMARY KEY,
    id text NOT NULL UNIQUE,
    root_id text NOT NULL REFERENCES collaboration_roots(id),
    session_id text NOT NULL,
    invocation_id text NOT NULL UNIQUE,
    target jsonb NOT NULL,
    continuation_id text UNIQUE REFERENCES collaboration_continuations(id),
    state text NOT NULL CHECK (state IN ('queued','dispatching','running','terminal')),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE UNIQUE INDEX IF NOT EXISTS collaboration_coordinator_initial ON collaboration_coordinator_activations(root_id) WHERE continuation_id IS NULL;
COMMIT;
