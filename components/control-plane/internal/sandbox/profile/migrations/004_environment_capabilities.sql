ALTER TABLE environment_config_environments ADD COLUMN IF NOT EXISTS capabilities jsonb NOT NULL DEFAULT '[]'::jsonb;
ALTER TABLE environment_config_environments ADD COLUMN IF NOT EXISTS instructions text NOT NULL DEFAULT '';
