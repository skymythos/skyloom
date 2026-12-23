-- MessageEnabled asks the control plane to hold the provider bot long
-- connection with the saved credentials. Exactly one provider per
-- organization may own that connection; the partial unique index backs the
-- service-level check for concurrent saves.
ALTER TABLE enterprise_connector.provider_configs
    ADD COLUMN IF NOT EXISTS message_enabled boolean NOT NULL DEFAULT false;
CREATE UNIQUE INDEX IF NOT EXISTS provider_configs_one_message_channel_per_organization
    ON enterprise_connector.provider_configs(organization_id) WHERE message_enabled;
