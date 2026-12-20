CREATE TABLE IF NOT EXISTS document_sync_import_tokens (
    task_id text PRIMARY KEY REFERENCES document_sync_roots(id),
    id text NOT NULL UNIQUE,
    workspace_id text NOT NULL,
    created_by text NOT NULL,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    secret_hash bytea NOT NULL UNIQUE,
    target_hash text NOT NULL
);
