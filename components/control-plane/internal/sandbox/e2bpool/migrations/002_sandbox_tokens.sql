CREATE TABLE IF NOT EXISTS e2b_sandbox_tokens (
    cluster_id TEXT NOT NULL,
    sandbox_id TEXT NOT NULL,
    key_version TEXT NOT NULL,
    ciphertext TEXT NOT NULL,
    domain TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (cluster_id, sandbox_id)
);
