-- P5 治理: the Workspace-level bindable chat allowlist and its enforcement
-- switch. Enforcement is an explicit boolean, not "the list is non-empty":
-- adding the first entry must not silently lock out every other chat.
-- Replay-safe: Migrate runs on every boot.
CREATE TABLE IF NOT EXISTS agent_cowork_chat_allowlist (
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    provider text NOT NULL CHECK (provider <> ''),
    external_chat_id text NOT NULL CHECK (external_chat_id <> ''),
    note text NOT NULL DEFAULT '',
    created_by uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (workspace_id, provider, external_chat_id)
);

CREATE TABLE IF NOT EXISTS agent_cowork_workspace_policies (
    workspace_id text PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
    enforce_chat_allowlist boolean NOT NULL DEFAULT false,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_by uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    updated_at timestamptz NOT NULL
);
