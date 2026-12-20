ALTER TABLE workspace_chat_conversations
    ADD COLUMN IF NOT EXISTS deleted_at timestamptz NULL;

CREATE INDEX IF NOT EXISTS workspace_chat_conversations_active_idx
    ON workspace_chat_conversations(user_id, workspace_id, conversation_type, updated_at DESC)
    WHERE deleted_at IS NULL;
