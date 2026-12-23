CREATE TABLE IF NOT EXISTS git_connectors (
    id text PRIMARY KEY,
    name text NOT NULL,
    provider text NOT NULL CHECK (provider IN ('github', 'gitlab')),
    base_url text NOT NULL,
    api_base_url text NOT NULL,
    enabled boolean NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS git_connectors_base_url_unique
    ON git_connectors (lower(base_url));

CREATE TABLE IF NOT EXISTS user_git_credentials (
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    connector_id text NOT NULL REFERENCES git_connectors(id) ON DELETE CASCADE,
    configured boolean NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (user_id, connector_id)
);

CREATE TABLE IF NOT EXISTS user_git_credential_revisions (
    user_id uuid NOT NULL,
    connector_id text NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    ciphertext text NULL,
    wrapped_dek text NULL,
    key_version text NULL,
    configured boolean NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (user_id, connector_id, revision),
    FOREIGN KEY (user_id, connector_id) REFERENCES user_git_credentials(user_id, connector_id) ON DELETE CASCADE,
    CHECK ((configured AND ciphertext IS NOT NULL AND wrapped_dek IS NOT NULL AND key_version IS NOT NULL)
        OR (NOT configured AND ciphertext IS NULL AND wrapped_dek IS NULL AND key_version IS NULL))
);

CREATE TABLE IF NOT EXISTS platform_git_credentials (
    connector_id text PRIMARY KEY REFERENCES git_connectors(id) ON DELETE CASCADE,
    configured boolean NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS platform_git_credential_revisions (
    connector_id text NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    ciphertext text NULL,
    wrapped_dek text NULL,
    key_version text NULL,
    configured boolean NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (connector_id, revision),
    FOREIGN KEY (connector_id) REFERENCES platform_git_credentials(connector_id) ON DELETE CASCADE,
    CHECK ((configured AND ciphertext IS NOT NULL AND wrapped_dek IS NOT NULL AND key_version IS NOT NULL)
        OR (NOT configured AND ciphertext IS NULL AND wrapped_dek IS NULL AND key_version IS NULL))
);
