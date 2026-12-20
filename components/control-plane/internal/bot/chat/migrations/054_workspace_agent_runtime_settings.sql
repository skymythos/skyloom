CREATE TABLE IF NOT EXISTS workspace_agent_runtime_settings (
    singleton BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (singleton),
    turn_timeout_seconds INTEGER NOT NULL CHECK (turn_timeout_seconds >= 60 AND turn_timeout_seconds <= 3600),
    revision BIGINT NOT NULL CHECK (revision > 0),
    updated_by TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);
