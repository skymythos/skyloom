ALTER TABLE environment_config_environments ADD COLUMN IF NOT EXISTS runtime_image_id text NOT NULL DEFAULT '';
