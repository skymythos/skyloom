-- 老配置 employee_id 保持空值；新员工只精确匹配本人 EmployeeID，不继承同角色另一实例。
BEGIN;
SELECT pg_advisory_xact_lock(hashtext('fusion:collaborationrun:employee-profile'));
ALTER TABLE role_use_profiles ADD COLUMN IF NOT EXISTS employee_id text NOT NULL DEFAULT '';
DO $$
DECLARE old_constraint text;
BEGIN
 FOR old_constraint IN SELECT conname FROM pg_constraint WHERE conrelid='role_use_profiles'::regclass AND contype='u' AND pg_get_constraintdef(oid)='UNIQUE (owner_user_id, workspace_id, project_id, agent_id, revision)'
 LOOP EXECUTE format('ALTER TABLE role_use_profiles DROP CONSTRAINT %I',old_constraint); END LOOP;
 IF NOT EXISTS(SELECT 1 FROM pg_constraint WHERE conrelid='role_use_profiles'::regclass AND conname='role_use_profiles_employee_revision') THEN
 ALTER TABLE role_use_profiles ADD CONSTRAINT role_use_profiles_employee_revision UNIQUE(owner_user_id,workspace_id,project_id,agent_id,employee_id,revision);
 END IF;
END $$;
CREATE INDEX IF NOT EXISTS role_use_profiles_employee_lookup ON role_use_profiles(owner_user_id,workspace_id,employee_id,agent_id,project_id,revision DESC);
COMMIT;
