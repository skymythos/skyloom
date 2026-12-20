CREATE TABLE IF NOT EXISTS workspace_git_credentials (
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    connector_id text NOT NULL REFERENCES git_connectors(id),
    revision bigint NOT NULL CHECK (revision > 0),
    configured boolean NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (workspace_id, connector_id)
);
CREATE TABLE IF NOT EXISTS workspace_git_credential_revisions (
    workspace_id text NOT NULL,
    connector_id text NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    ciphertext text NOT NULL DEFAULT '',
    wrapped_dek text NOT NULL DEFAULT '',
    key_version text NOT NULL DEFAULT '',
    configured boolean NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (workspace_id, connector_id, revision),
    FOREIGN KEY (workspace_id, connector_id) REFERENCES workspace_git_credentials(workspace_id, connector_id) ON DELETE CASCADE
);
