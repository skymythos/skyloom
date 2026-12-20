-- 历史快照保持空值；个人执行入口会拒绝将其当作个人凭据恢复。
ALTER TABLE workspace_agent_turns
    ADD COLUMN IF NOT EXISTS model_credential_user_id text NOT NULL DEFAULT '';
