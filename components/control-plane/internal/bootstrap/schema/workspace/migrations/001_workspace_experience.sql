CREATE TABLE IF NOT EXISTS workspace_resource_states (
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    kind text NOT NULL,
    resource_id text NOT NULL,
    favorite boolean NOT NULL DEFAULT false,
    installed boolean NOT NULL DEFAULT false,
    last_opened_at timestamptz NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_at timestamptz NOT NULL,
    PRIMARY KEY(user_id,workspace_id,kind,resource_id)
);
CREATE TABLE IF NOT EXISTS workspace_notifications (
    id text PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    kind text NOT NULL,
    title text NOT NULL,
    detail text NOT NULL DEFAULT '',
    link text NOT NULL DEFAULT '',
    read_at timestamptz NULL,
    created_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS workspace_notifications_user_idx ON workspace_notifications(user_id,workspace_id,created_at DESC);
CREATE TABLE IF NOT EXISTS workspace_chat_conversations (
    id text PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    title text NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS workspace_chat_conversations_user_idx ON workspace_chat_conversations(user_id,workspace_id,updated_at DESC);
CREATE TABLE IF NOT EXISTS workspace_chat_messages (
    id text PRIMARY KEY,
    conversation_id text NOT NULL REFERENCES workspace_chat_conversations(id) ON DELETE CASCADE,
    role text NOT NULL CHECK (role IN ('user','assistant')),
    text text NOT NULL,
    action text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS workspace_chat_messages_conversation_idx ON workspace_chat_messages(conversation_id,created_at,id);
CREATE TABLE IF NOT EXISTS workspace_model_policies (
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    model_key text NOT NULL,
    enabled boolean NOT NULL,
    monthly_token_limit bigint NOT NULL CHECK (monthly_token_limit >= 0),
    monthly_cost_limit_usd double precision NOT NULL CHECK (monthly_cost_limit_usd >= 0),
    revision bigint NOT NULL CHECK (revision > 0),
    updated_by uuid NOT NULL REFERENCES users(id),
    updated_at timestamptz NOT NULL,
    PRIMARY KEY(workspace_id,model_key)
);
CREATE TABLE IF NOT EXISTS workspace_connector_definitions (
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    id text NOT NULL,
    name text NOT NULL,
    category text NOT NULL,
    description text NOT NULL DEFAULT '',
    environment_name text NOT NULL DEFAULT '',
    authorization_url text NOT NULL DEFAULT '',
    custom boolean NOT NULL,
    exposed boolean NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_by uuid NOT NULL REFERENCES users(id),
    updated_at timestamptz NOT NULL,
    PRIMARY KEY(workspace_id,id)
);
CREATE TABLE IF NOT EXISTS workspace_governance_audit (
    id bigserial PRIMARY KEY,
    workspace_id text NOT NULL,
    resource_kind text NOT NULL,
    resource_id text NOT NULL,
    action text NOT NULL,
    actor_user_id uuid NOT NULL REFERENCES users(id),
    revision bigint NOT NULL,
    occurred_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS workspace_governance_audit_resource_idx ON workspace_governance_audit(workspace_id,resource_kind,resource_id,occurred_at DESC);
