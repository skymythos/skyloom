-- Agent Cowork 助手已退役，Fusion Bot 取代了它。这个文件曾经加入 agent_cowork 会话类型
-- 和 agent_cowork_id 列；现在删除这些会话，并恢复 010 和 019 的约束。
-- 每次启动都会重复执行：没有 agent_cowork 会话、列和旧约束时，所有语句都不做任何事。

-- 先删除 Turn：Turn 以 RESTRICT 引用消息，所以不能依赖会话的级联删除顺序。
-- Turn 的事件、作业、提议、记忆证据和学习引用随 Turn 级联删除。
DELETE FROM workspace_agent_turns
WHERE conversation_id IN (SELECT id FROM workspace_chat_conversations WHERE conversation_type = 'agent_cowork');
DELETE FROM workspace_chat_context_resets
WHERE conversation_id IN (SELECT id FROM workspace_chat_conversations WHERE conversation_type = 'agent_cowork');
-- 消息和其它依赖行随会话级联删除。
DELETE FROM workspace_chat_conversations WHERE conversation_type = 'agent_cowork';

ALTER TABLE workspace_chat_conversations DROP CONSTRAINT IF EXISTS workspace_chat_conversations_agent_cowork_check;

DO $$ BEGIN
    IF EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'workspace_chat_conversations_type_check'
          AND conrelid = 'workspace_chat_conversations'::regclass
          AND pg_get_constraintdef(oid) LIKE '%agent_cowork%'
    ) THEN
        ALTER TABLE workspace_chat_conversations DROP CONSTRAINT workspace_chat_conversations_type_check;
        ALTER TABLE workspace_chat_conversations
            ADD CONSTRAINT workspace_chat_conversations_type_check
            CHECK (conversation_type IN ('assistant_chat', 'agent_session'));
    END IF;
    IF EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'workspace_chat_conversations_runtime_check'
          AND conrelid = 'workspace_chat_conversations'::regclass
          AND pg_get_constraintdef(oid) LIKE '%agent_cowork%'
    ) THEN
        ALTER TABLE workspace_chat_conversations DROP CONSTRAINT workspace_chat_conversations_runtime_check;
        ALTER TABLE workspace_chat_conversations
            ADD CONSTRAINT workspace_chat_conversations_runtime_check
            CHECK (
                (conversation_type = 'assistant_chat' AND runtime_id = '')
                OR (conversation_type = 'agent_session' AND runtime_id IN ('', 'codex', 'claude'))
            );
    END IF;
END $$;

ALTER TABLE workspace_chat_conversations DROP COLUMN IF EXISTS agent_cowork_id;
