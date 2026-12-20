ALTER TABLE user_personal_development_environments
    ADD COLUMN IF NOT EXISTS resource_upgrade_json jsonb NOT NULL DEFAULT 'null'::jsonb;
ALTER TABLE user_personal_development_environments
    ADD COLUMN IF NOT EXISTS resource_upgrade_receipt_json jsonb NOT NULL DEFAULT 'null'::jsonb;
