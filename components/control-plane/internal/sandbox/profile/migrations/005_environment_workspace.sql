ALTER TABLE environment_config_environments ADD COLUMN IF NOT EXISTS workspace_id text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS environment_config_environments_workspace_idx ON environment_config_environments (workspace_id);
