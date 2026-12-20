ALTER TABLE collaboration_enrollment_intents ADD COLUMN IF NOT EXISTS replacement_of text NOT NULL DEFAULT '';
ALTER TABLE collaboration_work_notices ADD COLUMN IF NOT EXISTS content_digest text NOT NULL DEFAULT '';
ALTER TABLE collaboration_work_notices DROP CONSTRAINT IF EXISTS collaboration_work_notices_kind_check;
ALTER TABLE collaboration_work_notices ADD CONSTRAINT collaboration_work_notices_kind_check CHECK(kind IN ('change','enrollment','help'));
