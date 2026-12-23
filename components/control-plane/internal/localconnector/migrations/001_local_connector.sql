CREATE TABLE IF NOT EXISTS local_connector_pairings (
    code_hash text PRIMARY KEY,
    user_id uuid NOT NULL,
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS local_connector_pairings_user_idx
    ON local_connector_pairings(user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS local_connector_bindings (
    user_id uuid PRIMARY KEY,
    device_id text NOT NULL,
    device_name text NOT NULL DEFAULT '',
    os text NOT NULL DEFAULT '',
    arch text NOT NULL DEFAULT '',
    version text NOT NULL DEFAULT '',
    token_hash text NOT NULL DEFAULT '',
    dispatched_directories_json jsonb NOT NULL DEFAULT '[]'::jsonb,
    revision bigint NOT NULL DEFAULT 1,
    online boolean NOT NULL DEFAULT false,
    last_seen_at timestamptz NULL,
    disabled_reason text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS local_connector_bindings_token_idx
    ON local_connector_bindings(token_hash)
    WHERE token_hash <> '';
