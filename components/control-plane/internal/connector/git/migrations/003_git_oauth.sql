ALTER TABLE user_git_credential_revisions ADD COLUMN IF NOT EXISTS authorization_type text NOT NULL DEFAULT '';
ALTER TABLE user_git_credential_revisions ADD COLUMN IF NOT EXISTS expires_at timestamptz NULL;
CREATE TABLE IF NOT EXISTS git_oauth_configs (
 connector_id text PRIMARY KEY REFERENCES git_connectors(id) ON DELETE CASCADE,
 client_id text NOT NULL, ciphertext text NOT NULL, wrapped_dek text NOT NULL,
 key_version text NOT NULL, revision bigint NOT NULL, updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS git_oauth_transactions (
 state_hash text PRIMARY KEY, connector_id text NOT NULL REFERENCES git_connectors(id) ON DELETE CASCADE,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE, ciphertext text NOT NULL,
 wrapped_dek text NOT NULL, key_version text NOT NULL, return_to text NOT NULL, redirect_uri text NOT NULL,
 connector_revision bigint NOT NULL, config_revision bigint NOT NULL, credential_revision bigint NOT NULL,
 expires_at timestamptz NOT NULL
);
