CREATE TABLE IF NOT EXISTS managed_run_secrets (
    workspace_id TEXT NOT NULL,
    run_id TEXT NOT NULL,
    key_version TEXT NOT NULL,
    ciphertext TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (workspace_id, run_id),
    FOREIGN KEY (workspace_id, run_id)
        REFERENCES managed_runs (workspace_id, run_id)
        ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS managed_run_secrets_updated_idx
    ON managed_run_secrets (updated_at);
