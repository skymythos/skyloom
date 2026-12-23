-- 普通交流可以只分享受权消息，不强制源 Work。已有源 Root 时仍保存可追溯关联。
-- 本文件每次启动都会执行，所有语句必须可重复。
BEGIN;
SELECT pg_advisory_xact_lock(hashtext('fusion:collaborationrun:share-source-root'));

ALTER TABLE collaboration_share_snapshots ALTER COLUMN source_root_id DROP NOT NULL;

COMMIT;
