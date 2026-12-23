ALTER TABLE custom_connector.user_authorizations
    ADD COLUMN IF NOT EXISTS refresh_started_at timestamptz;
