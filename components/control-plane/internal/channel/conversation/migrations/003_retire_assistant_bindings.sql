-- Agent Cowork 助手已退役。群绑定只作为编排结果去向保留；助手私聊绑定没有可执行的身份，
-- 所以删除。然后删除 agent_cowork_id 列。没有这个列时，所有语句都不做任何事。
DO $$ BEGIN
    IF EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_name = 'lark_channel_chat_bindings' AND column_name = 'agent_cowork_id'
    ) THEN
        DELETE FROM lark_channel_chat_bindings
        WHERE chat_type = 'direct' AND COALESCE(agent_cowork_id, '') <> '';
        UPDATE lark_channel_chat_bindings SET agent_cowork_id = NULL WHERE agent_cowork_id IS NOT NULL;
        ALTER TABLE lark_channel_chat_bindings DROP COLUMN agent_cowork_id;
    END IF;
END $$;
