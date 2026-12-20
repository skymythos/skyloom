-- Migrate existing personal environments away from the untraceable activity
-- counter. Earlier migrations remain replayable; this idempotent drop runs
-- after them on both fresh and upgraded databases.
ALTER TABLE user_personal_development_environments
    DROP COLUMN IF EXISTS lease_count;
