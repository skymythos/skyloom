-- 员工保存当前配置；执行快照与经验继续由执行和记忆领域保存。
CREATE TABLE IF NOT EXISTS fusion_employee (
 employee_id text PRIMARY KEY,
 owner_user_id text NOT NULL,
 kind text NOT NULL CHECK (kind IN ('root','professional')),
 display_name text NOT NULL,
 lifecycle text NOT NULL CHECK (lifecycle IN ('active','retired')),
 revision bigint NOT NULL CHECK (revision > 0),
 configuration jsonb NOT NULL DEFAULT 'null',
 template_id text NOT NULL DEFAULT '',
 formation_ref text NOT NULL DEFAULT '',
 formation_key text NOT NULL DEFAULT '',
 authoring_workspace_id text NOT NULL DEFAULT '',
 author_user_id text NOT NULL DEFAULT '',
 last_editor_user_id text NOT NULL DEFAULT '',
 read_only boolean NOT NULL DEFAULT false,
 source_employee_id text NOT NULL DEFAULT '',
 source_asset_id text NOT NULL DEFAULT '',
 source_version text NOT NULL DEFAULT '',
 source_workspace_id text NOT NULL DEFAULT '',
 share_asset_id text NOT NULL DEFAULT '',
 share_version text NOT NULL DEFAULT '',
 share_employee_revision bigint NOT NULL DEFAULT 0,
 created_at timestamptz NOT NULL,
 updated_at timestamptz NOT NULL,
 UNIQUE(owner_user_id,employee_id),
 CHECK (kind <> 'root' OR lifecycle='active')
);
CREATE UNIQUE INDEX IF NOT EXISTS fusion_employee_one_root ON fusion_employee(owner_user_id) WHERE kind='root';
CREATE UNIQUE INDEX IF NOT EXISTS fusion_employee_formation ON fusion_employee(owner_user_id,formation_key) WHERE formation_key<>'';
CREATE INDEX IF NOT EXISTS fusion_employee_directory ON fusion_employee(owner_user_id,created_at,employee_id);
CREATE TABLE IF NOT EXISTS fusion_employee_command (
 owner_user_id text NOT NULL,
 idempotency_key text NOT NULL,
 action text NOT NULL,
 fingerprint text NOT NULL,
 result jsonb NOT NULL,
 PRIMARY KEY(owner_user_id,idempotency_key)
);

-- 存量表新增头像字段；空值由客户端按员工身份选择稳定默认头像。
ALTER TABLE fusion_employee ADD COLUMN IF NOT EXISTS avatar_preset text NOT NULL DEFAULT '';

ALTER TABLE fusion_employee ADD COLUMN IF NOT EXISTS configuration jsonb NOT NULL DEFAULT 'null';
ALTER TABLE fusion_employee ADD COLUMN IF NOT EXISTS template_id text NOT NULL DEFAULT '';
-- 存量直接雇佣（有模板且无形成来源）按用户确认保持只读；形成员工和自有创作不受影响。
ALTER TABLE fusion_employee ADD COLUMN IF NOT EXISTS authoring_workspace_id text NOT NULL DEFAULT '';
ALTER TABLE fusion_employee ADD COLUMN IF NOT EXISTS author_user_id text NOT NULL DEFAULT '';
ALTER TABLE fusion_employee ADD COLUMN IF NOT EXISTS last_editor_user_id text NOT NULL DEFAULT '';
ALTER TABLE fusion_employee ADD COLUMN IF NOT EXISTS read_only boolean NOT NULL DEFAULT false;
ALTER TABLE fusion_employee ADD COLUMN IF NOT EXISTS source_employee_id text NOT NULL DEFAULT '';
ALTER TABLE fusion_employee ADD COLUMN IF NOT EXISTS source_asset_id text NOT NULL DEFAULT '';
ALTER TABLE fusion_employee ADD COLUMN IF NOT EXISTS source_version text NOT NULL DEFAULT '';
ALTER TABLE fusion_employee ADD COLUMN IF NOT EXISTS source_workspace_id text NOT NULL DEFAULT '';
ALTER TABLE fusion_employee ADD COLUMN IF NOT EXISTS share_asset_id text NOT NULL DEFAULT '';
ALTER TABLE fusion_employee ADD COLUMN IF NOT EXISTS share_version text NOT NULL DEFAULT '';
ALTER TABLE fusion_employee ADD COLUMN IF NOT EXISTS share_employee_revision bigint NOT NULL DEFAULT 0;
UPDATE fusion_employee SET read_only=true WHERE read_only=false AND template_id<>'' AND formation_ref='' AND authoring_workspace_id='';
UPDATE fusion_employee SET author_user_id=owner_user_id WHERE author_user_id='' AND kind='professional';
CREATE INDEX IF NOT EXISTS fusion_employee_authoring ON fusion_employee(authoring_workspace_id,created_at,employee_id) WHERE authoring_workspace_id<>'';

-- 使用反馈只记录提交者的私人意见；它不修改员工配置、修订号或共享快照。
CREATE TABLE IF NOT EXISTS fusion_employee_feedback (
 feedback_id text PRIMARY KEY,
 employee_id text NOT NULL,
 source_employee_id text NOT NULL DEFAULT '',
 author_user_id text NOT NULL,
 workspace_id text NOT NULL DEFAULT '',
 content text NOT NULL,
 work_record_id text NOT NULL DEFAULT '',
 idempotency_key text NOT NULL,
 fingerprint text NOT NULL,
 created_at timestamptz NOT NULL,
 UNIQUE(author_user_id, idempotency_key)
);
CREATE INDEX IF NOT EXISTS fusion_employee_feedback_employee ON fusion_employee_feedback(employee_id, created_at DESC);
CREATE INDEX IF NOT EXISTS fusion_employee_feedback_source ON fusion_employee_feedback(source_employee_id, created_at DESC) WHERE source_employee_id <> '';
UPDATE fusion_employee SET display_name = 'SkyBot' WHERE kind = 'root' AND display_name = 'FusionBot';
