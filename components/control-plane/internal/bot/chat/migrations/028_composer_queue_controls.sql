CREATE TABLE IF NOT EXISTS workspace_chat_queue_controls (
 conversation_id text PRIMARY KEY REFERENCES workspace_chat_conversations(id),
 revision bigint NOT NULL DEFAULT 1 CHECK(revision>0),
 paused boolean NOT NULL DEFAULT false,
 editing_turn_id text NOT NULL DEFAULT ''
);
ALTER TABLE workspace_agent_turns ADD COLUMN IF NOT EXISTS queue_priority bigint NOT NULL DEFAULT 0;
ALTER TABLE workspace_agent_turn_jobs ADD COLUMN IF NOT EXISTS queue_priority bigint NOT NULL DEFAULT 0;
