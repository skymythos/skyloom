ALTER TABLE workspace_chat_conversations
    ADD COLUMN IF NOT EXISTS runtime_id text NOT NULL DEFAULT '';

DO $$ BEGIN
    ALTER TABLE workspace_chat_conversations
        ADD CONSTRAINT workspace_chat_conversations_runtime_check
        CHECK (
            (conversation_type = 'assistant_chat' AND runtime_id = '')
            OR (conversation_type = 'agent_session' AND runtime_id IN ('', 'codex', 'claude'))
        );
EXCEPTION
    WHEN duplicate_object THEN NULL;
END $$;
