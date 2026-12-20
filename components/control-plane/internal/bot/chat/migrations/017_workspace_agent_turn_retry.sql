ALTER TABLE workspace_agent_turns
    ADD COLUMN IF NOT EXISTS retry_source_turn_id text NULL REFERENCES workspace_agent_turns(id) ON DELETE CASCADE;

CREATE UNIQUE INDEX IF NOT EXISTS workspace_agent_turns_retry_source_unique_idx
    ON workspace_agent_turns (retry_source_turn_id)
    WHERE retry_source_turn_id IS NOT NULL;
