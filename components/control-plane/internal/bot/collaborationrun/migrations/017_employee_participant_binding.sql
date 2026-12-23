BEGIN;
SELECT pg_advisory_xact_lock(hashtext('fusion:collaborationrun:employee-participants'));
ALTER TABLE collaboration_participants ADD COLUMN IF NOT EXISTS employee_id text NOT NULL DEFAULT '';
-- 同Role的不同员工必须占独立槽；旧记录为空，保留旧的同Role单槽行为。
UPDATE collaboration_participants p SET employee_id=u.employee_id FROM role_use_profiles u
WHERE p.employee_id='' AND p.profile_digest<>'' AND p.profile_digest=u.profile_digest
 AND p.owner_user_id=u.owner_user_id AND p.workspace_id=u.workspace_id AND p.agent_id=u.agent_id
 AND u.employee_id<>'' AND (u.project_id='' OR (p.project_authority='execution_project' AND p.project_id=u.project_id));
DROP INDEX IF EXISTS collaboration_participants_current_slot;
CREATE UNIQUE INDEX collaboration_participants_current_slot
 ON collaboration_participants(root_id,agent_id,employee_id)
 WHERE membership_state IN ('active','retiring');

COMMIT;
