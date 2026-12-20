-- Agent Cowork: a Workspace-owned assistant with its own non-login service
-- user. Replay-safe: Migrate runs on every boot.
CREATE TABLE IF NOT EXISTS agent_coworks (
    id text PRIMARY KEY CHECK (id LIKE 'acw-%'),
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE RESTRICT,
    name text NOT NULL CHECK (name <> ''),
    description text NOT NULL DEFAULT '',
    agent_bot_id text NOT NULL CHECK (agent_bot_id <> ''),
    environment_id text NULL,
    service_user_id uuid NOT NULL UNIQUE REFERENCES users(id) ON DELETE RESTRICT,
    enabled boolean NOT NULL DEFAULT true,
    revision bigint NOT NULL CHECK (revision > 0),
    created_by uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    updated_by uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    UNIQUE (workspace_id, name)
);
CREATE INDEX IF NOT EXISTS agent_coworks_workspace_idx ON agent_coworks(workspace_id, lower(name), id);
