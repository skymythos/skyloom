CREATE SCHEMA IF NOT EXISTS enterprise_connector;

CREATE TABLE IF NOT EXISTS enterprise_connector.oauth_transactions (
    id text PRIMARY KEY,
    purpose text NOT NULL CHECK (purpose IN ('login','content_grant')),
    provider text NOT NULL,
    state_hash bytea NOT NULL UNIQUE,
    verifier_ciphertext text NOT NULL,
    verifier_key_version text NOT NULL,
    nonce text NOT NULL,
    owner_user_id text NULL,
    workspace_id text NULL,
    return_to text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz NULL,
    CHECK ((purpose = 'login' AND owner_user_id IS NULL AND workspace_id IS NULL) OR (purpose = 'content_grant' AND owner_user_id IS NOT NULL AND workspace_id IS NOT NULL))
);
CREATE INDEX IF NOT EXISTS oauth_transactions_expiry_idx ON enterprise_connector.oauth_transactions (expires_at) WHERE consumed_at IS NULL;

CREATE TABLE IF NOT EXISTS enterprise_connector.content_connections (
    id text PRIMARY KEY,
    provider text NOT NULL,
    workspace_id text NOT NULL,
    owner_user_id text NOT NULL,
    external_tenant_id text NOT NULL DEFAULT '',
    granted_scopes text[] NOT NULL DEFAULT '{}',
    status text NOT NULL CHECK (status IN ('active','expired','revoked')),
    expires_at timestamptz NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    revoked_at timestamptz NULL
);
CREATE INDEX IF NOT EXISTS content_connections_owner_idx ON enterprise_connector.content_connections (workspace_id, owner_user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS enterprise_connector.connection_credentials (
    connection_id text PRIMARY KEY REFERENCES enterprise_connector.content_connections(id) ON DELETE CASCADE,
    ciphertext text NOT NULL,
    key_version text NOT NULL,
    expires_at timestamptz NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS enterprise_connector.sync_runs (
    id text PRIMARY KEY,
    connection_id text NOT NULL REFERENCES enterprise_connector.content_connections(id) ON DELETE CASCADE,
    project_id text NOT NULL,
    external_document_id text NULL,
    status text NOT NULL CHECK (status IN ('created','updated','unchanged','failed')),
    failure text NOT NULL DEFAULT '',
    started_at timestamptz NOT NULL,
    finished_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS sync_runs_connection_idx ON enterprise_connector.sync_runs (connection_id, started_at DESC);
