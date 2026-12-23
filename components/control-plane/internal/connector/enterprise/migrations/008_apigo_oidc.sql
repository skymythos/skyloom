ALTER TABLE enterprise_connector.provider_configs
    ADD COLUMN IF NOT EXISTS oidc_issuer text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS oidc_key_ciphertext text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS oidc_key_version text NOT NULL DEFAULT '';

ALTER TABLE enterprise_connector.provider_configs
    DROP CONSTRAINT IF EXISTS provider_configs_apigo_capabilities;
ALTER TABLE enterprise_connector.provider_configs
    ADD CONSTRAINT provider_configs_apigo_capabilities
    CHECK (id <> 'apigo' OR (NOT content_enabled AND NOT message_enabled AND NOT auto_provision AND external_tenant_id = '' AND region = 'global'));
