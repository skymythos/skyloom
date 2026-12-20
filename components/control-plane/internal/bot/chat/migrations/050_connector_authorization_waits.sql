CREATE TABLE IF NOT EXISTS chat_authorization_waits (
    wait_id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL,
    workspace_id TEXT NOT NULL,
    conversation_id TEXT NOT NULL,
    conversation_type TEXT NOT NULL DEFAULT 'agent_session',
    turn_id TEXT NOT NULL,
    native_session_id TEXT NOT NULL DEFAULT '',
    work_mode TEXT NOT NULL DEFAULT 'default',
    agent_bot_id TEXT NOT NULL DEFAULT '',
    runtime_id TEXT NOT NULL DEFAULT '',
    connector_kind TEXT NOT NULL CHECK (connector_kind IN ('git', 'lark', 'tracker', 'custom_mcp')),
    connector_id TEXT NOT NULL DEFAULT '',
    provider TEXT NOT NULL DEFAULT '',
    reason TEXT NOT NULL,
    credential_revision_before BIGINT NOT NULL DEFAULT 0,
    credential_revision_after BIGINT NOT NULL DEFAULT 0,
    state TEXT NOT NULL CHECK (state IN ('pending', 'authorized', 'expired', 'cancelled')),
    continuation_turn_id TEXT NOT NULL DEFAULT '',
    revision BIGINT NOT NULL DEFAULT 1,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    authorized_at TIMESTAMPTZ,
    UNIQUE (user_id, workspace_id, conversation_id, turn_id, connector_kind, connector_id, provider)
);

CREATE INDEX IF NOT EXISTS idx_chat_authorization_waits_pending
    ON chat_authorization_waits (user_id, connector_kind, state, expires_at);

CREATE INDEX IF NOT EXISTS idx_chat_authorization_waits_conversation
    ON chat_authorization_waits (user_id, workspace_id, conversation_id, created_at);
