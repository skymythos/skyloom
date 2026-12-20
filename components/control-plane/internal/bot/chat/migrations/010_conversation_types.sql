ALTER TABLE workspace_chat_conversations
    ADD COLUMN IF NOT EXISTS conversation_type text NOT NULL DEFAULT 'agent_session';

DO $$ BEGIN
    ALTER TABLE workspace_chat_conversations
        ADD CONSTRAINT workspace_chat_conversations_type_check
        CHECK (conversation_type IN ('assistant_chat', 'agent_session'));
EXCEPTION
    WHEN duplicate_object THEN NULL;
END $$;

CREATE INDEX IF NOT EXISTS workspace_chat_conversations_type_idx
    ON workspace_chat_conversations(user_id, workspace_id, conversation_type, updated_at DESC);
