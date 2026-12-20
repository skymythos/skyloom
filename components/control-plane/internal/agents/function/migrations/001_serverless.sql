CREATE TABLE IF NOT EXISTS serverless_functions (
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    id text NOT NULL,
    name text NOT NULL,
    description text NOT NULL DEFAULT '',
    flow_id text NOT NULL,
    flow_version text NOT NULL,
    repository text NOT NULL,
    base_branch text NOT NULL,
    gateway_id text NOT NULL,
    model text NOT NULL,
    enabled boolean NOT NULL DEFAULT false,
    created_by uuid NOT NULL REFERENCES users(id),
    revision bigint NOT NULL CHECK (revision > 0),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (workspace_id, id)
);
CREATE TABLE IF NOT EXISTS serverless_triggers (
    workspace_id text NOT NULL,
    id text NOT NULL,
    function_id text NOT NULL,
    name text NOT NULL,
    type text NOT NULL CHECK (type IN ('manual','http')),
    path text NOT NULL DEFAULT '',
    enabled boolean NOT NULL DEFAULT false,
    created_by uuid NOT NULL REFERENCES users(id),
    revision bigint NOT NULL CHECK (revision > 0),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (workspace_id, id),
    FOREIGN KEY (workspace_id, function_id) REFERENCES serverless_functions(workspace_id, id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS serverless_invocations (
    id text PRIMARY KEY,
    workspace_id text NOT NULL,
    function_id text NOT NULL,
    trigger_id text NULL,
    task_id text NULL,
    status text NOT NULL,
    inputs jsonb NOT NULL DEFAULT '{}'::jsonb,
    failure text NOT NULL DEFAULT '',
    created_by uuid NOT NULL REFERENCES users(id),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    FOREIGN KEY (workspace_id, function_id) REFERENCES serverless_functions(workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS serverless_invocations_workspace_idx ON serverless_invocations(workspace_id, created_at DESC);
