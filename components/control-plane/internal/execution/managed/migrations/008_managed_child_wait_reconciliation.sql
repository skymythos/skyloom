CREATE INDEX IF NOT EXISTS managed_runs_child_wait_reconciliation_idx
    ON managed_runs (workspace_id, run_id)
    WHERE state = 'waiting' AND wait_kind IN ('child_task', '');
