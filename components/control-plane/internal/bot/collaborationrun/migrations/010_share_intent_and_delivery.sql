-- 分享意图和发布回执是独立控制事实。正文留在受权消息域，这里只保存引用。
-- 本文件每次启动都会执行，所有语句必须可重复。
BEGIN;
SELECT pg_advisory_xact_lock(hashtext('fusion:collaborationrun:share-delivery'));

ALTER TABLE collaboration_share_snapshots
    ADD COLUMN IF NOT EXISTS intent text NOT NULL DEFAULT 'publish',
    ADD COLUMN IF NOT EXISTS delivery_state text NOT NULL DEFAULT 'pending',
    ADD COLUMN IF NOT EXISTS content_ref text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS target_conversation_id text NOT NULL DEFAULT '';

ALTER TABLE collaboration_share_snapshots DROP CONSTRAINT IF EXISTS collaboration_share_intent_check;
ALTER TABLE collaboration_share_snapshots ADD CONSTRAINT collaboration_share_intent_check
    CHECK (intent IN ('publish', 'discuss', 'continue'));

ALTER TABLE collaboration_share_snapshots DROP CONSTRAINT IF EXISTS collaboration_share_delivery_state_check;
ALTER TABLE collaboration_share_snapshots ADD CONSTRAINT collaboration_share_delivery_state_check
    CHECK (delivery_state IN ('pending', 'unknown', 'success'));

COMMIT;
