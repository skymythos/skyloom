CREATE TABLE IF NOT EXISTS skill_workspace_drafts (
    id text PRIMARY KEY,
    scope text NOT NULL CHECK (scope IN ('public', 'workspace_private')),
    workspace_id text NULL,
    name text NOT NULL,
    draft jsonb NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_at timestamptz NOT NULL,
    CONSTRAINT skill_workspace_scope_workspace CHECK (
        (scope = 'public') OR
        (scope = 'workspace_private' AND workspace_id IS NOT NULL)
    )
);
