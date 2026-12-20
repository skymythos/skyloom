CREATE TABLE IF NOT EXISTS llm_gateways (
    id text PRIMARY KEY,
    name text NOT NULL,
    base_url text NOT NULL,
    models jsonb NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE llm_gateways ADD COLUMN IF NOT EXISTS protocols jsonb NOT NULL DEFAULT '[]'::jsonb;
CREATE TABLE IF NOT EXISTS user_llm_credentials (
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    gateway_id text NOT NULL REFERENCES llm_gateways(id) ON DELETE CASCADE,
    ciphertext text NULL,
    wrapped_dek text NULL,
    key_version text NULL,
    configured boolean NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (user_id, gateway_id),
    CHECK ((configured AND ciphertext IS NOT NULL AND wrapped_dek IS NOT NULL AND key_version IS NOT NULL)
        OR (NOT configured AND ciphertext IS NULL AND wrapped_dek IS NULL AND key_version IS NULL))
);
