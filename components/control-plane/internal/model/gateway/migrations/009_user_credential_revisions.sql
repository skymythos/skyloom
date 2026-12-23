CREATE TABLE IF NOT EXISTS user_llm_credential_revisions (
    user_id uuid NOT NULL,
    gateway_id text NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    ciphertext text NOT NULL,
    wrapped_dek text NOT NULL,
    key_version text NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (user_id, gateway_id, revision),
    FOREIGN KEY (user_id, gateway_id)
        REFERENCES user_llm_credentials(user_id, gateway_id) ON DELETE CASCADE
);

INSERT INTO user_llm_credential_revisions
    (user_id, gateway_id, revision, ciphertext, wrapped_dek, key_version, updated_at)
SELECT user_id, gateway_id, revision, ciphertext, wrapped_dek, key_version, updated_at
FROM user_llm_credentials WHERE configured
ON CONFLICT DO NOTHING;
