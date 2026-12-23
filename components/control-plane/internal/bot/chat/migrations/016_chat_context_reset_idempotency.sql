CREATE TABLE IF NOT EXISTS workspace_chat_context_resets (
    user_id uuid NOT NULL,
    workspace_id text NOT NULL,
    idempotency_key text NOT NULL,
    conversation_id text NOT NULL,
    reset_at timestamptz NOT NULL,
    PRIMARY KEY (user_id, workspace_id, idempotency_key)
);

CREATE INDEX IF NOT EXISTS workspace_chat_context_resets_conversation_idx
    ON workspace_chat_context_resets(conversation_id);
