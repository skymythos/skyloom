CREATE TABLE IF NOT EXISTS platform_llm_credentials (
    gateway_id text PRIMARY KEY REFERENCES llm_gateways(id) ON DELETE CASCADE,
    configured boolean NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS platform_llm_credential_revisions (
    gateway_id text NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    ciphertext text NULL,
    wrapped_dek text NULL,
    key_version text NULL,
    configured boolean NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (gateway_id, revision),
    FOREIGN KEY (gateway_id) REFERENCES platform_llm_credentials(gateway_id) ON DELETE CASCADE,
    CHECK ((configured AND ciphertext IS NOT NULL AND wrapped_dek IS NOT NULL AND key_version IS NOT NULL)
        OR (NOT configured AND ciphertext IS NULL AND wrapped_dek IS NULL AND key_version IS NULL))
);
