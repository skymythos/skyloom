ALTER TABLE workspace_agent_turns ADD COLUMN IF NOT EXISTS model_subscription_revision text NOT NULL DEFAULT '';
