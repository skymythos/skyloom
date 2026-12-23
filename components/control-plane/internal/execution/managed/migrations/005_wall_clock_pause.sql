ALTER TABLE managed_runs
    ADD COLUMN IF NOT EXISTS active_elapsed_ms BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS suspended_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS wait_expires_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS wait_revision BIGINT NOT NULL DEFAULT 0;

CREATE INDEX IF NOT EXISTS managed_runs_wait_expiry_idx
    ON managed_runs (wait_expires_at)
    WHERE state = 'waiting' AND wait_expires_at IS NOT NULL;
