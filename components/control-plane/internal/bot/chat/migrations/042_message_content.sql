-- 新正文独立于旧 text；NULL 表示尚未迁移的历史消息，[] 表示明确的空正文。
ALTER TABLE workspace_chat_messages ADD COLUMN IF NOT EXISTS content jsonb;
ALTER TABLE workspace_chat_messages ADD COLUMN IF NOT EXISTS content_revision bigint NOT NULL DEFAULT 0;
DO $$ BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'workspace_chat_message_content_array' AND conrelid = 'workspace_chat_messages'::regclass) THEN
        ALTER TABLE workspace_chat_messages ADD CONSTRAINT workspace_chat_message_content_array
            CHECK (content IS NULL OR jsonb_typeof(content) = 'array');
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'workspace_chat_message_content_revision' AND conrelid = 'workspace_chat_messages'::regclass) THEN
        ALTER TABLE workspace_chat_messages ADD CONSTRAINT workspace_chat_message_content_revision
            CHECK (content_revision >= 0);
    END IF;
END $$;
