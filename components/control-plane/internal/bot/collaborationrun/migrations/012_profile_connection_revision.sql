-- 只保存选中连接的配置版本，令牌刷新版本仍由 OAuth 授权仓储管理。
ALTER TABLE role_use_profiles ADD COLUMN IF NOT EXISTS connection_revision bigint NOT NULL DEFAULT 0 CHECK (connection_revision >= 0);
ALTER TABLE role_use_profiles ADD COLUMN IF NOT EXISTS profile_digest text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS role_use_profiles_frozen ON role_use_profiles(owner_user_id, workspace_id, agent_id, profile_digest) WHERE profile_digest <> '';
