ALTER TABLE managed_runs
    ADD COLUMN IF NOT EXISTS wait_kind TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS pending_approval_json JSONB NOT NULL DEFAULT '{}'::jsonb;

CREATE INDEX IF NOT EXISTS managed_runs_wait_kind_expiry_idx
    ON managed_runs (wait_kind, wait_expires_at)
    WHERE state = 'waiting' AND wait_expires_at IS NOT NULL;
