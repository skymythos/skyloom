-- managed 角色记忆冻结意图：只保存 Frame 引用与摘要，记忆正文永远不进入 PG。
ALTER TABLE role_agent_sessions ADD COLUMN IF NOT EXISTS memory_intent jsonb;
-- 首次 Start 之前固定的云执行环境事实（owner/环境标识/generation），只含标识，不含凭据。
ALTER TABLE role_agent_sessions ADD COLUMN IF NOT EXISTS execution_target jsonb;
