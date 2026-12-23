-- 群内继续工作使用独立来源，不能伪装成 Web 或 IM 消息。
-- 本文件每次启动都会执行，所有语句必须可重复。
BEGIN;
SELECT pg_advisory_xact_lock(hashtext('fusion:collaborationrun:share-continuation'));

ALTER TABLE collaboration_roots DROP CONSTRAINT IF EXISTS collaboration_roots_source_kind_check;
ALTER TABLE collaboration_roots ADD CONSTRAINT collaboration_roots_source_kind_check
    CHECK (source_kind IN ('web_turn', 'im_message', 'share_continuation', 'group_invocation'));

COMMIT;
