CREATE TABLE IF NOT EXISTS local_connector_import_stagings (
    user_id uuid PRIMARY KEY,
    staging_id text NOT NULL,
    device_name text NOT NULL DEFAULT '',
    manifest_json jsonb NOT NULL,
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
