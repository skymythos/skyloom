CREATE TABLE IF NOT EXISTS workspace_agent_repository_clone_jobs (
    id uuid PRIMARY KEY,
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    conversation_id text NOT NULL REFERENCES workspace_chat_conversations(id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    request_id text NOT NULL CHECK (length(request_id) BETWEEN 1 AND 128),
    request_sha256 text NOT NULL CHECK (length(request_sha256) = 64),
    repository_url text NOT NULL CHECK (length(repository_url) BETWEEN 1 AND 4096),
    branch text NOT NULL DEFAULT '',
    directory text NOT NULL DEFAULT '',
    connector_id text NOT NULL DEFAULT '',
    destination_key text NOT NULL CHECK (length(destination_key) BETWEEN 1 AND 128),
    state text NOT NULL CHECK (state IN ('queued','running','succeeded','failed','interrupted')),
    path text NOT NULL CHECK (path ~ '^repositories/[^/]+$'),
    error_code text NOT NULL DEFAULT '',
    lease_owner text NOT NULL DEFAULT '',
    lease_until timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    UNIQUE (user_id, conversation_id, request_id)
);

CREATE UNIQUE INDEX IF NOT EXISTS workspace_agent_repository_clone_active_destination_uq
    ON workspace_agent_repository_clone_jobs(user_id, workspace_id, conversation_id, destination_key)
    WHERE state IN ('queued','running');

CREATE INDEX IF NOT EXISTS workspace_agent_repository_clone_claim_idx
    ON workspace_agent_repository_clone_jobs(created_at, id)
    WHERE state = 'queued';

CREATE INDEX IF NOT EXISTS workspace_agent_repository_clone_running_lease_idx
    ON workspace_agent_repository_clone_jobs(lease_until)
    WHERE state = 'running';
