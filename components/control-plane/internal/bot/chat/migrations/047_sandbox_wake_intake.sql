CREATE TABLE IF NOT EXISTS chat_sandbox_wake_intakes (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL,
    workspace_id TEXT NOT NULL,
    conversation_id TEXT NOT NULL,
    message_id TEXT NOT NULL,
    turn_id TEXT NOT NULL,
    idempotency_key TEXT NOT NULL,
    request_sha256 TEXT NOT NULL,
    is_new_conversation BOOLEAN NOT NULL DEFAULT FALSE,
    is_main_input BOOLEAN NOT NULL DEFAULT FALSE,
    status TEXT NOT NULL CHECK (status IN ('pending', 'handing_off', 'handed_off', 'canceled', 'failed')),
    revision BIGINT NOT NULL DEFAULT 1,
    attempt_count INTEGER NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    failure_code TEXT NOT NULL DEFAULT '',
    failure_message TEXT NOT NULL DEFAULT '',
    request_json JSONB NOT NULL,
    preview_json JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (user_id, workspace_id, idempotency_key)
);

CREATE INDEX IF NOT EXISTS idx_chat_sandbox_wake_intakes_pending
    ON chat_sandbox_wake_intakes (status, next_attempt_at, created_at);

CREATE INDEX IF NOT EXISTS idx_chat_sandbox_wake_intakes_conversation
    ON chat_sandbox_wake_intakes (user_id, workspace_id, conversation_id, created_at);

CREATE TABLE IF NOT EXISTS chat_sandbox_directory_cache (
    user_id TEXT NOT NULL,
    workspace_id TEXT NOT NULL,
    conversations_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    projects_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, workspace_id)
);
