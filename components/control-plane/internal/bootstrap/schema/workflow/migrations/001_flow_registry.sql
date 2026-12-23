CREATE TABLE IF NOT EXISTS workflow_flow_definitions (
    workspace_id TEXT NOT NULL,
    name TEXT NOT NULL,
    draft JSONB,
    tag_revision BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (workspace_id, name)
);

CREATE TABLE IF NOT EXISTS workflow_flow_releases (
    workspace_id TEXT NOT NULL,
    name TEXT NOT NULL,
    version TEXT NOT NULL,
    spec JSONB NOT NULL,
    digest TEXT NOT NULL,
    published_at TEXT NOT NULL,
    notes TEXT NOT NULL,
    PRIMARY KEY (workspace_id, name, version),
    FOREIGN KEY (workspace_id, name) REFERENCES workflow_flow_definitions(workspace_id, name) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS workflow_flow_tags (
    workspace_id TEXT NOT NULL,
    name TEXT NOT NULL,
    tag TEXT NOT NULL,
    version TEXT NOT NULL,
    PRIMARY KEY (workspace_id, name, tag),
    FOREIGN KEY (workspace_id, name, version) REFERENCES workflow_flow_releases(workspace_id, name, version) ON DELETE RESTRICT
);

CREATE TABLE IF NOT EXISTS workflow_generated_flow_snapshots (
    workspace_id TEXT NOT NULL,
    task_id TEXT NOT NULL,
    revision BIGINT NOT NULL,
    snapshot JSONB NOT NULL,
    sha256 TEXT NOT NULL,
    approved BOOLEAN NOT NULL DEFAULT FALSE,
    approved_by TEXT NOT NULL DEFAULT '',
    approved_at TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    PRIMARY KEY (workspace_id, task_id, revision)
);
