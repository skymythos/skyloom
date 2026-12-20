ALTER TABLE user_personal_development_environments
    ADD COLUMN IF NOT EXISTS tier text NOT NULL DEFAULT 'workstation' CHECK (tier IN ('companion', 'workstation'));
