ALTER TABLE enterprise_connector.provider_configs
    ADD COLUMN IF NOT EXISTS lark_read_tools text[] NOT NULL DEFAULT '{}';

ALTER TABLE enterprise_connector.content_connections
    ADD COLUMN IF NOT EXISTS app_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS external_subject text NOT NULL DEFAULT '';
