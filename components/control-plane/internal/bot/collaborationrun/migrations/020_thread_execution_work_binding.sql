BEGIN;
SELECT pg_advisory_xact_lock(hashtext('fusion:collaborationrun:migrate'));
ALTER TABLE collaboration_thread_executions
    ADD COLUMN IF NOT EXISTS work_item_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS execution_generation bigint NOT NULL DEFAULT 0 CHECK (execution_generation >= 0),
    ADD COLUMN IF NOT EXISTS requirements_revision bigint NOT NULL DEFAULT 0 CHECK (requirements_revision >= 0),
    ADD COLUMN IF NOT EXISTS accepted_at timestamptz,
    ADD COLUMN IF NOT EXISTS last_stage text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS last_error text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS failure_count integer NOT NULL DEFAULT 0 CHECK (failure_count >= 0),
    ADD COLUMN IF NOT EXISTS next_observe_at timestamptz;
UPDATE collaboration_thread_executions
    SET accepted_at = updated_at
    WHERE state = 'accepted' AND accepted_at IS NULL;
COMMIT;
