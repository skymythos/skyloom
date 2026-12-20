ALTER TABLE workspace_agent_turns
    ADD COLUMN IF NOT EXISTS work_mode text NOT NULL DEFAULT 'default'
    CHECK (work_mode IN ('default', 'plan'));
