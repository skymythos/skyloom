BEGIN;
SELECT pg_advisory_xact_lock(hashtext('fusion:collaborationrun:migrate'));
CREATE TABLE IF NOT EXISTS collaboration_thread_continuation_receipts (
    receipt_id text PRIMARY KEY,
    continuation_id text NOT NULL REFERENCES collaboration_continuations(id),
    root_id text NOT NULL REFERENCES collaboration_roots(id),
    source_turn_id text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX IF NOT EXISTS collaboration_thread_continuation_batch
    ON collaboration_thread_continuation_receipts(continuation_id);
COMMIT;
