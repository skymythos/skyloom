-- 培养草稿按员工保存；在线资料只存引用，正文在准备和校验时按当前权限重新读取。
CREATE TABLE IF NOT EXISTS fusion_employee_cultivation (
 employee_id text PRIMARY KEY,
 authoring_workspace_id text NOT NULL DEFAULT '',
 revision bigint NOT NULL DEFAULT 0 CHECK (revision >= 0),
 base_employee_revision bigint NOT NULL DEFAULT 0 CHECK (base_employee_revision >= 0),
 materials jsonb NOT NULL DEFAULT '[]',
 guidance text NOT NULL DEFAULT '',
 changes jsonb NOT NULL DEFAULT '[]',
 updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS fusion_employee_cultivation_command (
 employee_id text NOT NULL,
 idempotency_key text NOT NULL,
 action text NOT NULL,
 fingerprint text NOT NULL,
 result jsonb NOT NULL,
 PRIMARY KEY(employee_id,idempotency_key)
);
