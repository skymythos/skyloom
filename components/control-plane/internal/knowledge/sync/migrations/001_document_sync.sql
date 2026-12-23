CREATE TABLE IF NOT EXISTS document_sync_roots (
    id text PRIMARY KEY,
    connection_id text NOT NULL,
    provider text NOT NULL,
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    external_root_id text NOT NULL,
    poll_interval_ns bigint NOT NULL CHECK (poll_interval_ns > 0),
    paused boolean NOT NULL DEFAULT false,
    status text NOT NULL CHECK (status IN ('active','authorization_failed')),
    cursor text NOT NULL DEFAULT '',
    checkpoint text NOT NULL DEFAULT '',
    scan_run_id text NOT NULL DEFAULT '',
    revision bigint NOT NULL CHECK (revision > 0),
    last_sync_at timestamptz NULL,
    last_success_at timestamptz NULL,
    last_error text NOT NULL DEFAULT '',
    lease_owner text NULL,
    lease_token text NULL,
    lease_expires_at timestamptz NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (connection_id, project_id, external_root_id),
    CHECK ((lease_owner IS NULL AND lease_token IS NULL AND lease_expires_at IS NULL)
        OR (lease_owner IS NOT NULL AND lease_token IS NOT NULL AND lease_expires_at IS NOT NULL))
);

CREATE INDEX IF NOT EXISTS document_sync_roots_schedule_idx
    ON document_sync_roots (paused, last_sync_at);

CREATE TABLE IF NOT EXISTS document_sync_documents (
    id text PRIMARY KEY,
    connection_id text NOT NULL,
    project_id text NOT NULL,
    provider text NOT NULL,
    external_document_id text NOT NULL,
    name text NOT NULL,
    canonical_url text NOT NULL DEFAULT '',
    external_revision text NOT NULL DEFAULT '',
    content_sha256 text NOT NULL DEFAULT '',
    target_document_id text NOT NULL DEFAULT '',
    target_revision bigint NOT NULL DEFAULT 0 CHECK (target_revision >= 0),
    state text NOT NULL CHECK (state IN ('active','quarantined','archived')),
    updated_at timestamptz NOT NULL,
    UNIQUE (connection_id, project_id, external_document_id)
);

CREATE TABLE IF NOT EXISTS document_sync_memberships (
    root_id text NOT NULL REFERENCES document_sync_roots(id) ON DELETE CASCADE,
    document_id text NOT NULL REFERENCES document_sync_documents(id) ON DELETE CASCADE,
    path text NOT NULL,
    parent_external_id text NOT NULL DEFAULT '',
    state text NOT NULL CHECK (state IN ('active','quarantined','archived')),
    missing_full_scans integer NOT NULL DEFAULT 0 CHECK (missing_full_scans >= 0),
    last_seen_run_id text NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (root_id, document_id)
);

CREATE INDEX IF NOT EXISTS document_sync_memberships_document_idx
    ON document_sync_memberships (document_id, root_id);

CREATE TABLE IF NOT EXISTS document_sync_runs (
    id text PRIMARY KEY,
    root_id text NOT NULL REFERENCES document_sync_roots(id) ON DELETE CASCADE,
    status text NOT NULL CHECK (status IN ('running','succeeded','partial','failed','authorization_failed')),
    cursor_before text NOT NULL DEFAULT '',
    cursor_after text NOT NULL DEFAULT '',
    checkpoint_before text NOT NULL DEFAULT '',
    checkpoint_after text NOT NULL DEFAULT '',
    full_scan boolean NOT NULL DEFAULT false,
    failure text NOT NULL DEFAULT '',
    started_at timestamptz NOT NULL,
    finished_at timestamptz NULL
);

CREATE INDEX IF NOT EXISTS document_sync_runs_root_time_idx
    ON document_sync_runs (root_id, started_at, id);

CREATE TABLE IF NOT EXISTS document_sync_run_items (
    run_id text NOT NULL REFERENCES document_sync_runs(id) ON DELETE CASCADE,
    ordinal integer NOT NULL CHECK (ordinal >= 0),
    external_document_id text NOT NULL,
    document_id text NOT NULL DEFAULT '',
    path text NOT NULL DEFAULT '',
    previous_path text NOT NULL DEFAULT '',
    status text NOT NULL CHECK (status IN ('imported','updated','unchanged','moved','quarantined','archived','failed')),
    reason text NOT NULL DEFAULT '',
    error text NOT NULL DEFAULT '',
    PRIMARY KEY (run_id, ordinal)
);
