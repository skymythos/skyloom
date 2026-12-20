ALTER TABLE workspace_agent_turns
    ADD COLUMN IF NOT EXISTS model_max_output_tokens bigint NOT NULL DEFAULT 0;
