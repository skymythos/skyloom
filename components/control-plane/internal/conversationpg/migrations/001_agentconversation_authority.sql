-- Phase A2: 将原沙盒内 agentconversation 36 表、groupcontext 投影与 metadata-archive 收口至控制面 PG + S3。
-- 所有业务表均按 (user_id, workspace_id) 隔离，大体积正文与事件载荷自动卸至 S3 transcriptstore。

CREATE TABLE IF NOT EXISTS ac_cutover_state (
    user_id TEXT NOT NULL,
    workspace_id TEXT NOT NULL,
    generation BIGINT NOT NULL DEFAULT 1,
    source_sqlite_sha256 TEXT NOT NULL DEFAULT '',
    cutover_state TEXT NOT NULL CHECK (cutover_state IN ('pending', 'imported', 'verified', 'live')),
    migrated_at TIMESTAMPTZ,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, workspace_id)
);

CREATE TABLE IF NOT EXISTS ac_conversations (
    user_id TEXT NOT NULL,
    workspace_id TEXT NOT NULL,
    id TEXT NOT NULL,
    document JSONB NOT NULL,
    deleted BOOLEAN NOT NULL DEFAULT FALSE,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, id)
);

CREATE INDEX IF NOT EXISTS idx_ac_conversations_workspace_updated
    ON ac_conversations (user_id, workspace_id, deleted, updated_at DESC);

CREATE TABLE IF NOT EXISTS ac_messages (
    user_id TEXT NOT NULL,
    id TEXT NOT NULL,
    conversation_id TEXT NOT NULL,
    ordinal BIGINT NOT NULL,
    document JSONB NOT NULL DEFAULT '{}'::jsonb,
    blob_key TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, id),
    FOREIGN KEY (user_id, conversation_id) REFERENCES ac_conversations (user_id, id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_ac_messages_conversation_ordinal
    ON ac_messages (user_id, conversation_id, ordinal);

CREATE TABLE IF NOT EXISTS ac_turns (
    user_id TEXT NOT NULL,
    id TEXT NOT NULL,
    conversation_id TEXT NOT NULL,
    workspace_id TEXT NOT NULL,
    status TEXT NOT NULL,
    document JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, id),
    FOREIGN KEY (user_id, conversation_id) REFERENCES ac_conversations (user_id, id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_ac_turns_active
    ON ac_turns (user_id, conversation_id, status);

CREATE TABLE IF NOT EXISTS ac_events (
    user_id TEXT NOT NULL,
    id TEXT NOT NULL,
    conversation_id TEXT NOT NULL,
    turn_id TEXT NOT NULL DEFAULT '',
    seq BIGINT NOT NULL,
    kind TEXT NOT NULL,
    payload JSONB NOT NULL DEFAULT '{}'::jsonb,
    blob_key TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, id),
    FOREIGN KEY (user_id, conversation_id) REFERENCES ac_conversations (user_id, id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_ac_events_conversation_seq
    ON ac_events (user_id, conversation_id, seq);

CREATE TABLE IF NOT EXISTS ac_projects (
    user_id TEXT NOT NULL,
    workspace_id TEXT NOT NULL,
    id TEXT NOT NULL,
    document JSONB NOT NULL,
    archived BOOLEAN NOT NULL DEFAULT FALSE,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, id)
);

CREATE TABLE IF NOT EXISTS ac_project_threads (
    user_id TEXT NOT NULL,
    workspace_id TEXT NOT NULL,
    id TEXT NOT NULL,
    project_id TEXT NOT NULL,
    worktree_branch TEXT NOT NULL DEFAULT '',
    document JSONB NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, id),
    FOREIGN KEY (user_id, project_id) REFERENCES ac_projects (user_id, id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS ac_auxiliary_records (
    user_id TEXT NOT NULL,
    workspace_id TEXT NOT NULL,
    table_kind TEXT NOT NULL,
    record_id TEXT NOT NULL,
    parent_id TEXT NOT NULL DEFAULT '',
    document JSONB NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, table_kind, record_id)
);

CREATE TABLE IF NOT EXISTS ac_group_projections (
    user_id TEXT NOT NULL,
    consumer_id TEXT NOT NULL,
    group_id TEXT NOT NULL,
    topic_id TEXT NOT NULL,
    generation TEXT NOT NULL,
    revision BIGINT NOT NULL,
    applied_seq BIGINT NOT NULL,
    snapshot_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, consumer_id, group_id, topic_id)
);

CREATE TABLE IF NOT EXISTS ac_session_metadata_archive (
    user_id TEXT NOT NULL,
    kind TEXT NOT NULL,
    identity TEXT NOT NULL,
    payload JSONB NOT NULL,
    archived_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, kind, identity)
);

CREATE TABLE IF NOT EXISTS ac_workspace_artifacts (
    user_id TEXT NOT NULL,
    workspace_id TEXT NOT NULL,
    area TEXT NOT NULL CHECK (area IN ('inputs', 'artifacts')),
    rel_path TEXT NOT NULL,
    s3_key TEXT NOT NULL,
    sha256 TEXT NOT NULL,
    size_bytes BIGINT NOT NULL,
    content_type TEXT NOT NULL DEFAULT 'application/octet-stream',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, workspace_id, area, rel_path)
);
