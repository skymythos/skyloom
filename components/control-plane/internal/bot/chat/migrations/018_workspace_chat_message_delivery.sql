ALTER TABLE workspace_chat_messages
    ADD COLUMN IF NOT EXISTS delivered_at timestamptz;

UPDATE workspace_chat_messages message
SET delivered_at = message.created_at
WHERE message.delivered_at IS NULL
  AND (message.role = 'assistant' OR NOT EXISTS (
      SELECT 1 FROM workspace_agent_turns turn WHERE turn.message_id = message.id
  ));

WITH delivered_messages AS (
    SELECT turn.message_id, MIN(COALESCE(
        (SELECT MIN(event.occurred_at) FROM workspace_agent_events event
         WHERE event.turn_id = turn.id AND event.type = 'turn.running'),
        (SELECT MIN(assistant.created_at) FROM workspace_chat_messages assistant
         WHERE assistant.turn_id = turn.id AND assistant.role = 'assistant'),
        turn.completed_at,
        turn.updated_at
    )) AS delivered_at
    FROM workspace_agent_turns turn
    JOIN workspace_agent_turn_jobs job ON job.turn_id = turn.id
    WHERE job.attempts > 0
    GROUP BY turn.message_id
)
UPDATE workspace_chat_messages message
SET delivered_at = delivered.delivered_at
FROM delivered_messages delivered
WHERE message.id = delivered.message_id
  AND message.delivered_at IS NULL;

CREATE INDEX IF NOT EXISTS workspace_chat_messages_conversation_delivery_idx
    ON workspace_chat_messages (conversation_id, delivered_at, id)
    WHERE delivered_at IS NOT NULL;
