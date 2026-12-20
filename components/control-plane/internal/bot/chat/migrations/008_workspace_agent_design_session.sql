ALTER TABLE workspace_agent_turns
    ADD COLUMN IF NOT EXISTS design_session JSONB NOT NULL DEFAULT '{}'::jsonb;
