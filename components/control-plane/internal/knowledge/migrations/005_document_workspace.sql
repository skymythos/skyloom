CREATE TABLE IF NOT EXISTS knowledge_control.folders (
    id text PRIMARY KEY,
    knowledge_base_id text NOT NULL REFERENCES knowledge_control.knowledge_bases(id),
    path text NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    created_by text NOT NULL,
    created_at timestamptz NOT NULL,
    updated_by text NOT NULL,
    updated_at timestamptz NOT NULL,
    archived_at timestamptz,
    CHECK (path <> '' AND path !~ '(^|/)\.\.(/|$)')
);

CREATE UNIQUE INDEX IF NOT EXISTS folders_active_path_idx
    ON knowledge_control.folders(knowledge_base_id, path)
    WHERE archived_at IS NULL;

CREATE TABLE IF NOT EXISTS knowledge_control.documents (
    id text PRIMARY KEY,
    knowledge_base_id text NOT NULL REFERENCES knowledge_control.knowledge_bases(id),
    path text NOT NULL,
    title text NOT NULL,
    kind text NOT NULL CHECK (kind IN ('document','attachment')),
    content_type text NOT NULL,
    draft_object_key text NOT NULL,
    draft_sha256 text NOT NULL CHECK (length(draft_sha256) = 64),
    draft_revision bigint NOT NULL CHECK (draft_revision > 0),
    published_revision_id text NOT NULL DEFAULT '',
    pending_published_revision_id text NOT NULL DEFAULT '',
    created_by text NOT NULL,
    created_at timestamptz NOT NULL,
    updated_by text NOT NULL,
    updated_at timestamptz NOT NULL,
    archived_at timestamptz,
    CHECK (path <> '' AND path !~ '(^|/)\.\.(/|$)')
);

CREATE UNIQUE INDEX IF NOT EXISTS documents_active_path_idx
    ON knowledge_control.documents(knowledge_base_id, path)
    WHERE archived_at IS NULL;

CREATE INDEX IF NOT EXISTS documents_kb_updated_idx
    ON knowledge_control.documents(knowledge_base_id, updated_at DESC)
    WHERE archived_at IS NULL;

CREATE TABLE IF NOT EXISTS knowledge_control.document_revisions (
    id text PRIMARY KEY,
    document_id text NOT NULL REFERENCES knowledge_control.documents(id),
    revision_number bigint NOT NULL CHECK (revision_number > 0),
    path text NOT NULL,
    title text NOT NULL,
    kind text NOT NULL CHECK (kind IN ('document','attachment')),
    content_type text NOT NULL,
    source_object_key text NOT NULL,
    source_sha256 text NOT NULL CHECK (length(source_sha256) = 64),
    backend_build_id text NOT NULL DEFAULT '',
    status text NOT NULL CHECK (status IN ('queued','parsing','embedding','indexing','ready','failed','cancelled','deleted')),
    failure text NOT NULL DEFAULT '',
    published_by text NOT NULL,
    created_at timestamptz NOT NULL,
    ready_at timestamptz,
    UNIQUE(document_id, revision_number)
);

CREATE INDEX IF NOT EXISTS document_revisions_history_idx
    ON knowledge_control.document_revisions(document_id, revision_number DESC);
