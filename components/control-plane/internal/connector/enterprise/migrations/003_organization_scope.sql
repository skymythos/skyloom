ALTER TABLE enterprise_connector.oauth_transactions
    ADD COLUMN IF NOT EXISTS organization_id uuid NOT NULL DEFAULT '00000000-0000-4000-8000-000000000001';

ALTER TABLE enterprise_connector.content_connections
    ADD COLUMN IF NOT EXISTS organization_id uuid NOT NULL DEFAULT '00000000-0000-4000-8000-000000000001';

ALTER TABLE enterprise_connector.provider_configs
    ADD COLUMN IF NOT EXISTS organization_id uuid NOT NULL DEFAULT '00000000-0000-4000-8000-000000000001';
ALTER TABLE enterprise_connector.provider_configs
	ADD COLUMN IF NOT EXISTS external_tenant_id text NOT NULL DEFAULT '';
ALTER TABLE enterprise_connector.provider_configs
	DROP CONSTRAINT IF EXISTS provider_configs_region_check;
ALTER TABLE enterprise_connector.provider_configs
	ADD CONSTRAINT provider_configs_region_check CHECK (region IN ('feishu','lark','global','china'));

ALTER TABLE enterprise_connector.provider_config_secrets
    ADD COLUMN IF NOT EXISTS organization_id uuid NOT NULL DEFAULT '00000000-0000-4000-8000-000000000001';

ALTER TABLE enterprise_connector.provider_config_secrets
	DROP CONSTRAINT IF EXISTS provider_config_secrets_provider_id_fkey;
ALTER TABLE enterprise_connector.provider_config_secrets
	DROP CONSTRAINT IF EXISTS provider_config_secrets_provider_config_fkey;
ALTER TABLE enterprise_connector.provider_config_secrets
    DROP CONSTRAINT IF EXISTS provider_config_secrets_pkey;
ALTER TABLE enterprise_connector.provider_configs
    DROP CONSTRAINT IF EXISTS provider_configs_pkey;
ALTER TABLE enterprise_connector.provider_configs
    ADD PRIMARY KEY (organization_id,id);
ALTER TABLE enterprise_connector.provider_config_secrets
    ADD PRIMARY KEY (organization_id,provider_id);
ALTER TABLE enterprise_connector.provider_config_secrets
    ADD CONSTRAINT provider_config_secrets_provider_config_fkey
    FOREIGN KEY (organization_id,provider_id)
    REFERENCES enterprise_connector.provider_configs(organization_id,id) ON DELETE CASCADE;

CREATE TABLE IF NOT EXISTS enterprise_connector.organization_im_policies (
    organization_id uuid PRIMARY KEY,
    active_provider text NOT NULL DEFAULT '',
    revision bigint NOT NULL CHECK (revision > 0),
    updated_by text NOT NULL,
    updated_at timestamptz NOT NULL
);

INSERT INTO enterprise_connector.organization_im_policies(organization_id,active_provider,revision,updated_by,updated_at)
SELECT '00000000-0000-4000-8000-000000000001',id,1,'migration',now()
FROM enterprise_connector.provider_configs
WHERE login_enabled OR content_enabled
ORDER BY CASE id WHEN 'lark' THEN 0 ELSE 1 END,id
LIMIT 1
ON CONFLICT (organization_id) DO NOTHING;
