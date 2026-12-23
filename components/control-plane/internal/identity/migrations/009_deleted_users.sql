-- 删除保留 users(id) 供业务历史引用，同时永久终止账户访问；每次启动可安全重放。
ALTER TABLE users ADD COLUMN IF NOT EXISTS deleted_at timestamptz NULL;
ALTER TABLE users ADD COLUMN IF NOT EXISTS deleted_by uuid NULL REFERENCES users(id) ON DELETE RESTRICT;
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_status_check;
ALTER TABLE users ADD CONSTRAINT users_status_check CHECK (status IN ('active','suspended','deactivated','deleted'));
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_deleted_audit_check;
ALTER TABLE users ADD CONSTRAINT users_deleted_audit_check
    CHECK ((status = 'deleted') = (deleted_at IS NOT NULL AND deleted_by IS NOT NULL));
