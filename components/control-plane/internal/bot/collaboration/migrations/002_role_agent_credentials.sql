CREATE TABLE IF NOT EXISTS role_agent_credentials (
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    agent_asset_id uuid NOT NULL REFERENCES marketplace_assets(id) ON DELETE CASCADE,
    scheme text NOT NULL CHECK (length(scheme) BETWEEN 1 AND 128),
    kind text NOT NULL CHECK (kind IN ('bearer','api_key')),
    header_name text NOT NULL DEFAULT '',
    ciphertext text NOT NULL,
    key_version text NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_at timestamptz NOT NULL,
    PRIMARY KEY(user_id,workspace_id,agent_asset_id,scheme)
);
