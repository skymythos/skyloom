CREATE TABLE IF NOT EXISTS sandbox_runtime_catalog (
    id smallint PRIMARY KEY CHECK (id = 1),
    configuration jsonb NOT NULL CHECK (
        jsonb_typeof(configuration) = 'object'
        AND NOT (configuration ?| ARRAY['revision', 'updatedBy', 'updatedAt'])
    ),
    revision bigint NOT NULL CHECK (revision > 0),
    updated_by text NOT NULL CHECK (btrim(updated_by) <> ''),
    updated_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS sandbox_runtime_workspace_overrides (
    workspace_id text PRIMARY KEY CHECK (btrim(workspace_id) <> ''),
    configuration jsonb,
    overridden boolean NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_by text NOT NULL CHECK (btrim(updated_by) <> ''),
    updated_at timestamptz NOT NULL,
    CHECK (
        (overridden AND configuration IS NOT NULL AND jsonb_typeof(configuration) = 'object'
         AND NOT (configuration ?| ARRAY['revision', 'updatedBy', 'updatedAt', 'workspaceId', 'overridden', 'overrideRevision']))
        OR (NOT overridden AND configuration IS NULL)
    )
);
