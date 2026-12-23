ALTER TABLE llm_gateways ADD COLUMN IF NOT EXISTS catalog_type text NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS llm_gateway_key_management (
    gateway_id text PRIMARY KEY REFERENCES llm_gateways(id),
    revision bigint NOT NULL CHECK (revision > 0),
    enabled boolean NOT NULL,
    provider text NOT NULL,
    base_url text NOT NULL,
    inference_url text NOT NULL,
    scope text NOT NULL,
    actor_user_id text NOT NULL,
    quota bigint NOT NULL,
    token_ciphertext text NOT NULL,
    token_version text NOT NULL
);

CREATE TABLE IF NOT EXISTS llm_gateway_key_deliveries (
    gateway_id text NOT NULL REFERENCES llm_gateway_key_management(gateway_id),
    subject_id text NOT NULL,
    generation bigint NOT NULL,
    attempted boolean NOT NULL,
    key_id text NOT NULL,
    key_ciphertext text NOT NULL,
    key_version text NOT NULL,
    credential_revision bigint NOT NULL,
    suspended boolean NOT NULL,
    retiring boolean NOT NULL,
    problem text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (gateway_id, subject_id)
);
