ALTER TABLE enterprise_connector.connection_credentials
    ADD COLUMN IF NOT EXISTS generation bigint NOT NULL DEFAULT 1 CHECK (generation > 0),
    ADD COLUMN IF NOT EXISTS refresh_state text NOT NULL DEFAULT '' CHECK (refresh_state IN ('','refreshing','retry','reauthorize')),
    ADD COLUMN IF NOT EXISTS refresh_lease_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS refresh_deadline timestamptz NULL,
    ADD COLUMN IF NOT EXISTS refresh_retry_at timestamptz NULL,
    ADD COLUMN IF NOT EXISTS refresh_token_expires_at timestamptz NULL;

ALTER TABLE enterprise_connector.connection_credentials
    DROP CONSTRAINT IF EXISTS connection_credentials_refresh_shape;

ALTER TABLE enterprise_connector.connection_credentials
    ADD CONSTRAINT connection_credentials_refresh_shape CHECK (
        (refresh_state = 'refreshing' AND refresh_lease_id <> '' AND refresh_deadline IS NOT NULL AND refresh_retry_at IS NULL)
        OR (refresh_state = 'retry' AND refresh_lease_id = '' AND refresh_deadline IS NULL AND refresh_retry_at IS NOT NULL)
        OR (refresh_state IN ('','reauthorize') AND refresh_lease_id = '' AND refresh_deadline IS NULL AND refresh_retry_at IS NULL)
    );
