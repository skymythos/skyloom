ALTER TABLE enterprise_connector.provider_configs
    ADD COLUMN IF NOT EXISTS new_user_workspace_enabled boolean NOT NULL DEFAULT false;

ALTER TABLE enterprise_connector.provider_configs
    DROP CONSTRAINT IF EXISTS provider_configs_new_user_workspace;
ALTER TABLE enterprise_connector.provider_configs
    ADD CONSTRAINT provider_configs_new_user_workspace
    CHECK (NOT new_user_workspace_enabled OR id = 'apigo');
