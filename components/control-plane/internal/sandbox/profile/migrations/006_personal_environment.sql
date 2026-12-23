ALTER TABLE environment_config_environments ADD COLUMN IF NOT EXISTS owner_user_id text NOT NULL DEFAULT '';
CREATE UNIQUE INDEX IF NOT EXISTS environment_config_personal_owner ON environment_config_environments(owner_user_id) WHERE owner_user_id<>'';
ALTER TABLE environment_config_environments ADD COLUMN IF NOT EXISTS capabilities_configured boolean NOT NULL DEFAULT false;
UPDATE environment_config_environments SET capabilities_configured=true WHERE capabilities<>'[]'::jsonb AND NOT capabilities_configured;
