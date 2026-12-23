CREATE SCHEMA IF NOT EXISTS knowledge_control;

CREATE TABLE IF NOT EXISTS knowledge_control.organization_runtimes (
    organization_id text PRIMARY KEY,
    base_url text NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_by text NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS knowledge_control.organization_runtime_credentials (
    organization_id text PRIMARY KEY REFERENCES knowledge_control.organization_runtimes(organization_id) ON DELETE CASCADE,
    ciphertext text NOT NULL,
    key_version text NOT NULL
);

CREATE TABLE IF NOT EXISTS knowledge_control.knowledge_bases (
    id text PRIMARY KEY,
	organization_id text NOT NULL,
    owner_workspace_id text NOT NULL,
	owner_subject_id text NOT NULL DEFAULT '',
	scope text NOT NULL CHECK (scope IN ('self','workspace','public')),
    project_id text NOT NULL DEFAULT '',
    name text NOT NULL,
    description text NOT NULL DEFAULT '',
    draft_backend_kb_id text NOT NULL,
    latest_release_id text NOT NULL DEFAULT '',
    status text NOT NULL CHECK (status IN ('active','archived','purged')),
    revision bigint NOT NULL CHECK (revision > 0),
    created_by text NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE INDEX IF NOT EXISTS knowledge_bases_owner_idx
    ON knowledge_control.knowledge_bases(organization_id, owner_workspace_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS knowledge_control.releases (
    id text PRIMARY KEY,
    knowledge_base_id text NOT NULL REFERENCES knowledge_control.knowledge_bases(id),
    backend_kb_id text NOT NULL DEFAULT '',
    backend_task_id text NOT NULL DEFAULT '',
    source_revision bigint NOT NULL CHECK (source_revision > 0),
    digest text NOT NULL DEFAULT '',
    status text NOT NULL CHECK (status IN ('publishing','ready','failed','archived','purged')),
    failure text NOT NULL DEFAULT '',
    published_by text NOT NULL,
    created_at timestamptz NOT NULL,
    ready_at timestamptz,
    archived_at timestamptz,
    purged_at timestamptz
);

CREATE INDEX IF NOT EXISTS releases_kb_created_idx
    ON knowledge_control.releases(knowledge_base_id, created_at DESC);

CREATE TABLE IF NOT EXISTS knowledge_control.grants (
    id text PRIMARY KEY,
    knowledge_base_id text NOT NULL REFERENCES knowledge_control.knowledge_bases(id),
    grantee_type text NOT NULL CHECK (grantee_type = 'workspace'),
    workspace_id text NOT NULL DEFAULT '',
    raw_file_download boolean NOT NULL DEFAULT false,
    granted_by text NOT NULL,
    granted_at timestamptz NOT NULL,
    revoked_by text NOT NULL DEFAULT '',
    revoked_at timestamptz,
    CHECK (workspace_id <> '')
);

CREATE UNIQUE INDEX IF NOT EXISTS grants_active_target_idx
    ON knowledge_control.grants(knowledge_base_id, grantee_type, workspace_id)
    WHERE revoked_at IS NULL;

CREATE TABLE IF NOT EXISTS knowledge_control.tombstones (
    knowledge_base_id text PRIMARY KEY,
    owner_workspace_id text NOT NULL,
    name text NOT NULL,
    purged_by text NOT NULL,
    purged_at timestamptz NOT NULL
);
