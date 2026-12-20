-- 墓碑保留原邮箱和 UUID 供历史引用，仅非删除账号占用邮箱。
-- 同邮箱重建必须 INSERT 新 UUID；停用账号仍受唯一约束保护。
CREATE UNIQUE INDEX IF NOT EXISTS users_undeleted_email_unique ON users(lower(email)) WHERE status <> 'deleted';
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_email_key;
