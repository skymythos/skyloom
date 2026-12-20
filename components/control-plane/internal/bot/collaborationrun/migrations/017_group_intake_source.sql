-- 群任务先受理再解析；来源由真实 invocation 证明，不伪造 Runner Turn。
BEGIN;
SELECT pg_advisory_xact_lock(hashtext('fusion:collaborationrun:group-intake'));
ALTER TABLE collaboration_roots DROP CONSTRAINT IF EXISTS collaboration_roots_source_kind_check;
ALTER TABLE collaboration_roots ADD CONSTRAINT collaboration_roots_source_kind_check
 CHECK (source_kind IN ('web_turn','im_message','share_continuation','group_invocation'));
COMMIT;
