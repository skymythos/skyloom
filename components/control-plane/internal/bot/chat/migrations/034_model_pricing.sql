ALTER TABLE workspace_agent_turns ADD COLUMN IF NOT EXISTS model_pricing JSONB NOT NULL DEFAULT '{}'::jsonb;
