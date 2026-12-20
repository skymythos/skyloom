CREATE TABLE IF NOT EXISTS workspace_agent_user_execution_preferences (
    user_id TEXT NOT NULL,
    workspace_id TEXT NOT NULL,
    default_runtime_id TEXT NOT NULL DEFAULT '',
    default_model_gateway_id TEXT NOT NULL DEFAULT '',
    default_model TEXT NOT NULL DEFAULT '',
    runtime_models JSONB NOT NULL DEFAULT '{}'::jsonb,
    revision BIGINT NOT NULL DEFAULT 1 CHECK (revision > 0),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, workspace_id)
);
