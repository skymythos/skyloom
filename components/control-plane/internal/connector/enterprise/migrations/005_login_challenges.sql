CREATE TABLE IF NOT EXISTS enterprise_connector.login_challenges (
    id text PRIMARY KEY,
    browser_nonce_hash bytea NOT NULL,
    oauth_state_hash bytea NOT NULL UNIQUE,
    outcome_ciphertext text NOT NULL DEFAULT '',
    outcome_key_version text NOT NULL DEFAULT '',
    outcome_expires_at timestamptz NULL,
    outcome_user_id text NOT NULL DEFAULT '',
    outcome_return_to text NOT NULL DEFAULT '',
    state text NOT NULL CHECK (state IN ('pending','authorized','canceled','completed')),
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    authorized_at timestamptz NULL,
    canceled_at timestamptz NULL,
    completed_at timestamptz NULL,
    CHECK ((state = 'pending' AND outcome_ciphertext = '' AND outcome_key_version = '' AND authorized_at IS NULL AND canceled_at IS NULL AND completed_at IS NULL)
        OR (state = 'authorized' AND outcome_ciphertext <> '' AND outcome_key_version <> '' AND authorized_at IS NOT NULL AND canceled_at IS NULL AND completed_at IS NULL)
        OR (state = 'canceled' AND canceled_at IS NOT NULL)
        OR (state = 'completed' AND outcome_ciphertext <> '' AND outcome_key_version <> '' AND authorized_at IS NOT NULL AND completed_at IS NOT NULL))
);

CREATE INDEX IF NOT EXISTS login_challenges_expiry_idx
    ON enterprise_connector.login_challenges (expires_at)
    WHERE state IN ('pending','authorized');
