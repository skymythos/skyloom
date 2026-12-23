ALTER TABLE skybot_schedule_runs
    ADD COLUMN IF NOT EXISTS schedule_snapshot JSONB,
    ADD COLUMN IF NOT EXISTS dispatch_started_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS input_message_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS next_check_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS cancel_requested_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS cancel_reason TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_skybot_schedule_runs_next_check
    ON skybot_schedule_runs ((COALESCE(next_check_at, started_at)), id)
    WHERE status IN ('claimed', 'waking', 'running');
