-- Turn sequence is intentionally local to a Turn. A Conversation-level replay
-- cursor therefore needs a separate immutable order allocated by PostgreSQL.
CREATE SEQUENCE IF NOT EXISTS workspace_agent_event_cursor_seq;

ALTER TABLE workspace_agent_events
    ADD COLUMN IF NOT EXISTS event_id bigint;

ALTER SEQUENCE workspace_agent_event_cursor_seq
    OWNED BY workspace_agent_events.event_id;

ALTER TABLE workspace_agent_events
    ALTER COLUMN event_id SET DEFAULT nextval('workspace_agent_event_cursor_seq');

UPDATE workspace_agent_events
SET event_id = nextval('workspace_agent_event_cursor_seq')
WHERE event_id IS NULL;

ALTER TABLE workspace_agent_events
    ALTER COLUMN event_id SET NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS workspace_agent_events_event_id_idx
    ON workspace_agent_events (event_id);

CREATE INDEX IF NOT EXISTS workspace_agent_events_turn_event_id_idx
    ON workspace_agent_events (turn_id, event_id);
