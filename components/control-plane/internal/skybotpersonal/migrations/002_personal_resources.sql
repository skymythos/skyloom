ALTER TABLE skybot_personal_runners
    ADD COLUMN IF NOT EXISTS resources JSONB NOT NULL DEFAULT '[]';

ALTER TABLE skybot_personal_jobs DROP CONSTRAINT IF EXISTS skybot_personal_jobs_kind_check;
ALTER TABLE skybot_personal_jobs ADD CONSTRAINT skybot_personal_jobs_kind_check
    CHECK (kind IN ('connect', 'disconnect', 'refresh', 'inference'));
