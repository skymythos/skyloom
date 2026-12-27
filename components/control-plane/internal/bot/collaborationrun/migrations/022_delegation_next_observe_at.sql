BEGIN;
SELECT pg_advisory_xact_lock(hashtext('fusion:collaborationrun:migrate'));
ALTER TABLE collaboration_delegations
    ADD COLUMN IF NOT EXISTS next_observe_at timestamptz,
    ADD COLUMN IF NOT EXISTS observe_polls integer NOT NULL DEFAULT 0 CHECK (observe_polls >= 0);
CREATE INDEX IF NOT EXISTS collaboration_delegations_observe_due
    ON collaboration_delegations (COALESCE(next_observe_at, lease_until), id) WHERE slot_held;
COMMIT;
