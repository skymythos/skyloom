ALTER TABLE user_personal_development_environments
    ADD COLUMN IF NOT EXISTS artifact_configuration_json jsonb NOT NULL DEFAULT 'null'::jsonb;
