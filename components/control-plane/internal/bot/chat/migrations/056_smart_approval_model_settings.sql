ALTER TABLE workspace_agent_runtime_settings
    ADD COLUMN IF NOT EXISTS smart_approval_gateway_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS smart_approval_model TEXT NOT NULL DEFAULT '';
