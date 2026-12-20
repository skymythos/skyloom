ALTER TABLE user_personal_development_environments
    ADD COLUMN IF NOT EXISTS runtime_upgrade_json jsonb NOT NULL DEFAULT 'null'::jsonb;
