CREATE SCHEMA IF NOT EXISTS custom_connector;

CREATE TABLE IF NOT EXISTS custom_connector.connectors (
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    id text NOT NULL,
    name text NOT NULL,
    description text NOT NULL DEFAULT '',
    environment_name text NOT NULL,
    authorization_url text NOT NULL,
    token_url text NOT NULL,
    client_id text NOT NULL,
    scopes text[] NOT NULL,
    exposed boolean NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_by uuid NOT NULL REFERENCES users(id),
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (workspace_id,id),
    UNIQUE (workspace_id,environment_name)
);

CREATE TABLE IF NOT EXISTS custom_connector.client_secrets (
    workspace_id text NOT NULL,
    connector_id text NOT NULL,
    ciphertext text NOT NULL,
    key_version text NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (workspace_id,connector_id),
    FOREIGN KEY (workspace_id,connector_id) REFERENCES custom_connector.connectors(workspace_id,id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS custom_connector.oauth_transactions (
    id text PRIMARY KEY,
    state_hash bytea NOT NULL UNIQUE,
    verifier_ciphertext text NOT NULL,
    verifier_key_version text NOT NULL,
    workspace_id text NOT NULL,
    connector_id text NOT NULL,
    connector_revision bigint NOT NULL CHECK (connector_revision > 0),
    owner_user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    return_to text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz NULL,
    FOREIGN KEY (workspace_id,connector_id) REFERENCES custom_connector.connectors(workspace_id,id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS custom_connector_oauth_expiry_idx ON custom_connector.oauth_transactions(expires_at) WHERE consumed_at IS NULL;

CREATE TABLE IF NOT EXISTS custom_connector.user_authorizations (
    owner_user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    workspace_id text NOT NULL,
    connector_id text NOT NULL,
    configured boolean NOT NULL,
    granted_scopes text[] NOT NULL DEFAULT '{}',
    expires_at timestamptz NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (owner_user_id,workspace_id,connector_id),
    FOREIGN KEY (workspace_id,connector_id) REFERENCES custom_connector.connectors(workspace_id,id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS custom_connector.user_authorization_revisions (
    owner_user_id uuid NOT NULL,
    workspace_id text NOT NULL,
    connector_id text NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    configured boolean NOT NULL,
    granted_scopes text[] NOT NULL DEFAULT '{}',
    expires_at timestamptz NULL,
    ciphertext text NULL,
    key_version text NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (owner_user_id,workspace_id,connector_id,revision),
    FOREIGN KEY (owner_user_id,workspace_id,connector_id) REFERENCES custom_connector.user_authorizations(owner_user_id,workspace_id,connector_id) ON DELETE CASCADE,
    CHECK ((configured AND ciphertext IS NOT NULL AND key_version IS NOT NULL) OR (NOT configured AND ciphertext IS NULL AND key_version IS NULL))
);
CREATE INDEX IF NOT EXISTS custom_connector_authorization_owner_idx ON custom_connector.user_authorizations(owner_user_id,workspace_id,updated_at DESC);
