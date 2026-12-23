-- 本人能力选择随 Working 会话固定。只含引用和摘要，不含 Secret。
ALTER TABLE role_agent_sessions ADD COLUMN IF NOT EXISTS capability_allowance jsonb;
