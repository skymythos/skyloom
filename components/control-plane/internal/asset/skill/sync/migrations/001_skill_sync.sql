CREATE TABLE IF NOT EXISTS skill_sync_sources (
    id text PRIMARY KEY,
    git_service_id text NOT NULL REFERENCES git_connectors(id) ON DELETE RESTRICT,
    repository text NOT NULL,
    git_ref text NOT NULL,
    discovery_root text NOT NULL,
    include_paths jsonb NOT NULL DEFAULT '[]'::jsonb,
    exclude_patterns jsonb NOT NULL DEFAULT '[]'::jsonb,
    scope text NOT NULL CHECK (scope IN ('public', 'workspace_private')),
    workspace_id text NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    owner_user_id text NOT NULL DEFAULT '',
    owner text NOT NULL DEFAULT '',
    poll_interval_ns bigint NOT NULL CHECK (poll_interval_ns BETWEEN 300000000000 AND 86400000000000),
    paused boolean NOT NULL DEFAULT false,
    revision bigint NOT NULL CHECK (revision > 0),
    last_sync_at timestamptz NULL,
    last_success_at timestamptz NULL,
    last_error text NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (scope = 'public'
        OR (scope = 'workspace_private' AND workspace_id IS NOT NULL))
);

ALTER TABLE skill_sync_sources
    ADD COLUMN IF NOT EXISTS owner text NOT NULL DEFAULT '';
ALTER TABLE skill_sync_sources
    ADD COLUMN IF NOT EXISTS owner_user_id text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS skill_sync_sources_schedule_idx
    ON skill_sync_sources (paused, last_sync_at);

CREATE TABLE IF NOT EXISTS skill_sync_bindings (
    source_id text NOT NULL REFERENCES skill_sync_sources(id) ON DELETE CASCADE,
    path text NOT NULL,
    capability_id text NOT NULL,
    name text NOT NULL,
    state text NOT NULL CHECK (state IN ('active', 'source_missing', 'detached')),
    resolved_commit text NOT NULL DEFAULT '',
    bundle_sha256 text NOT NULL DEFAULT '',
    version text NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (source_id, path),
    UNIQUE (source_id, capability_id)
);

CREATE TABLE IF NOT EXISTS skill_sync_runs (
    id text PRIMARY KEY,
    source_id text NOT NULL REFERENCES skill_sync_sources(id) ON DELETE CASCADE,
    resolved_commit text NOT NULL DEFAULT '',
    started_at timestamptz NOT NULL,
    finished_at timestamptz NOT NULL
);

CREATE INDEX IF NOT EXISTS skill_sync_runs_source_time_idx
    ON skill_sync_runs (source_id, started_at DESC, id);

CREATE TABLE IF NOT EXISTS skill_sync_run_items (
    run_id text NOT NULL REFERENCES skill_sync_runs(id) ON DELETE CASCADE,
    ordinal integer NOT NULL CHECK (ordinal >= 0),
    path text NOT NULL,
    name text NOT NULL DEFAULT '',
    capability_id text NOT NULL DEFAULT '',
    version text NOT NULL DEFAULT '',
    status text NOT NULL CHECK (status IN ('published', 'unchanged', 'failed', 'removed')),
    reason text NOT NULL DEFAULT '',
    error text NOT NULL DEFAULT '',
    PRIMARY KEY (run_id, ordinal)
);
