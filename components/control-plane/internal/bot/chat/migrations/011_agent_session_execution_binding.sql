ALTER TABLE workspace_chat_conversations
    ADD COLUMN IF NOT EXISTS agent_bot_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS agent_bot_revision bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS environment_generation bigint NOT NULL DEFAULT 0;

DO $$ BEGIN
    ALTER TABLE workspace_chat_conversations
        ADD CONSTRAINT workspace_chat_conversations_agent_session_binding_check
        CHECK (
            (agent_bot_id = '' AND agent_bot_revision = 0 AND environment_generation = 0)
            OR
            (conversation_type = 'agent_session' AND agent_bot_id <> '' AND agent_bot_revision > 0 AND environment_generation > 0)
        );
EXCEPTION
    WHEN duplicate_object THEN NULL;
END $$;
