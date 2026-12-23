ALTER TABLE workspace_chat_conversations
    ADD COLUMN IF NOT EXISTS assistant_features text[] NOT NULL DEFAULT '{}';

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM pg_constraint
        WHERE conname = 'workspace_chat_conversations_assistant_features_check'
          AND conrelid = 'workspace_chat_conversations'::regclass
    ) THEN
        ALTER TABLE workspace_chat_conversations
            ADD CONSTRAINT workspace_chat_conversations_assistant_features_check
            CHECK (assistant_features <@ ARRAY['agentbot','workflow','cowork','knowledge','marketplace','workspace','settings']::text[]);
    END IF;
END $$;
