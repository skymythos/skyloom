ALTER TABLE workspace_agent_turns ADD COLUMN IF NOT EXISTS model_gateway_id text NOT NULL DEFAULT '';
ALTER TABLE workspace_agent_turns ADD COLUMN IF NOT EXISTS model_gateway_revision bigint NOT NULL DEFAULT 0 CHECK (model_gateway_revision >= 0);
ALTER TABLE workspace_agent_turns ADD COLUMN IF NOT EXISTS model_credential_revision bigint NOT NULL DEFAULT 0 CHECK (model_credential_revision >= 0);
ALTER TABLE workspace_agent_turns ADD COLUMN IF NOT EXISTS model_logical_name text NOT NULL DEFAULT '';
ALTER TABLE workspace_agent_turns ADD COLUMN IF NOT EXISTS model_provider_id text NOT NULL DEFAULT '';
ALTER TABLE workspace_agent_turns ADD COLUMN IF NOT EXISTS model_id text NOT NULL DEFAULT '';
ALTER TABLE workspace_agent_turns ADD COLUMN IF NOT EXISTS model_protocol text NOT NULL DEFAULT '';
ALTER TABLE workspace_agent_turns ADD COLUMN IF NOT EXISTS model_base_url text NOT NULL DEFAULT '';
