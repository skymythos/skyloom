-- 分享快照保存已核验正文和当时的交付摘要；个人配置保存能力引用，不保存 Secret。
-- 本文件每次启动都会执行，所有语句必须可重复。
BEGIN;
SELECT pg_advisory_xact_lock(hashtext('fusion:collaborationrun:share-context'));

ALTER TABLE collaboration_share_snapshots
    ADD COLUMN IF NOT EXISTS content_text text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS delivery_artifact_digest text NOT NULL DEFAULT '';

ALTER TABLE role_use_profiles
    ADD COLUMN IF NOT EXISTS capability_refs jsonb NOT NULL DEFAULT '[]'::jsonb;

COMMIT;
