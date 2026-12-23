ALTER TABLE enterprise_connector.oauth_transactions
    ADD COLUMN IF NOT EXISTS provider_revision bigint NOT NULL DEFAULT 0 CHECK (provider_revision >= 0);

CREATE TABLE IF NOT EXISTS enterprise_connector.provider_configs (
    id text PRIMARY KEY,
    name text NOT NULL,
    region text NOT NULL CHECK (region IN ('feishu','lark')),
    app_id text NOT NULL,
    public_base_url text NOT NULL,
    login_enabled boolean NOT NULL,
    content_enabled boolean NOT NULL,
    auto_provision boolean NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_by text NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS enterprise_connector.provider_config_secrets (
    provider_id text PRIMARY KEY REFERENCES enterprise_connector.provider_configs(id) ON DELETE CASCADE,
    ciphertext text NOT NULL,
    key_version text NOT NULL,
    secret_revision bigint NOT NULL CHECK (secret_revision > 0),
    updated_at timestamptz NOT NULL
);
