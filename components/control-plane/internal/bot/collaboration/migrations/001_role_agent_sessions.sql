CREATE TABLE IF NOT EXISTS role_agent_recommendations (
    id uuid PRIMARY KEY,
    conversation_id text NOT NULL REFERENCES workspace_chat_conversations(id) ON DELETE CASCADE,
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    turn_id text NULL REFERENCES workspace_agent_turns(id) ON DELETE SET NULL,
    source text NOT NULL CHECK (source IN ('user','main_agent')),
    reason text NOT NULL CHECK (length(reason) BETWEEN 1 AND 2000),
    agent_lock jsonb NOT NULL,
    status text NOT NULL CHECK (status IN ('pending','confirmed','dismissed')),
    revision bigint NOT NULL CHECK (revision > 0),
    idempotency_key text NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    decided_at timestamptz NULL,
    UNIQUE(workspace_id,user_id,idempotency_key)
);
CREATE INDEX IF NOT EXISTS role_agent_recommendations_conversation_idx
    ON role_agent_recommendations(conversation_id,created_at,id);

CREATE TABLE IF NOT EXISTS role_agent_sessions (
    id uuid PRIMARY KEY,
    recommendation_id uuid NOT NULL UNIQUE REFERENCES role_agent_recommendations(id) ON DELETE CASCADE,
    conversation_id text NOT NULL REFERENCES workspace_chat_conversations(id) ON DELETE CASCADE,
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    agent_lock jsonb NOT NULL,
    status text NOT NULL CHECK (status IN ('ready','working','input_required','failed','left')),
    revision bigint NOT NULL CHECK (revision > 0),
    remote_context_id text NOT NULL DEFAULT '',
    remote_task_id text NOT NULL DEFAULT '',
    last_invocation_id text NOT NULL DEFAULT '',
    last_failure_code text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    left_at timestamptz NULL
);
CREATE INDEX IF NOT EXISTS role_agent_sessions_conversation_idx
    ON role_agent_sessions(conversation_id,created_at,id);

CREATE TABLE IF NOT EXISTS role_agent_events (
    id uuid PRIMARY KEY,
    conversation_id text NOT NULL REFERENCES workspace_chat_conversations(id) ON DELETE CASCADE,
    recommendation_id uuid NULL REFERENCES role_agent_recommendations(id) ON DELETE SET NULL,
    session_id uuid NULL REFERENCES role_agent_sessions(id) ON DELETE SET NULL,
    turn_id text NULL REFERENCES workspace_agent_turns(id) ON DELETE SET NULL,
    type text NOT NULL,
    actor_user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    data jsonb NOT NULL DEFAULT '{}'::jsonb,
    occurred_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS role_agent_events_conversation_idx
    ON role_agent_events(conversation_id,occurred_at,id);
