-- 未知作者及时间保持空值，不从首次编辑者推断创建身份。
ALTER TABLE workflow_stage_definitions
 ADD COLUMN IF NOT EXISTS created_by text NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS updated_by text NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS created_at text NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS updated_at text NOT NULL DEFAULT '';
