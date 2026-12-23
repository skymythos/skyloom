ALTER TABLE workspace_chat_conversations
    ADD COLUMN IF NOT EXISTS parent_conversation_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS parent_message_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS context_start_at timestamptz NULL;
ALTER TABLE workspace_chat_messages
    ADD COLUMN IF NOT EXISTS turn_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS skill_references jsonb NOT NULL DEFAULT '[]'::jsonb;
ALTER TABLE workspace_agent_turns
    ADD COLUMN IF NOT EXISTS model_context_window_tokens bigint NOT NULL DEFAULT 0;
-- Legacy user messages have an unambiguous Turn link. Do not infer assistant links.
UPDATE workspace_chat_messages AS message SET turn_id=turn.id
FROM workspace_agent_turns AS turn
WHERE message.id=turn.message_id AND message.turn_id='';
