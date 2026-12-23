ALTER TABLE custom_connector.connectors
    ADD COLUMN IF NOT EXISTS notification_origins text[] NOT NULL DEFAULT '{}';
