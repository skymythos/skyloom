ALTER TABLE workspace_agent_turns
    ADD COLUMN IF NOT EXISTS model_input_modalities JSONB NOT NULL DEFAULT '[]'::jsonb;
