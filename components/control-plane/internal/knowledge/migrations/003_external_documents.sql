CREATE TABLE IF NOT EXISTS knowledge_control.external_documents (
    workspace_id text NOT NULL,
    project_id text NOT NULL,
    provider text NOT NULL,
    external_document_id text NOT NULL,
    knowledge_base_id text NOT NULL REFERENCES knowledge_control.knowledge_bases(id),
    backend_document_id text NOT NULL,
    content_sha256 text NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (workspace_id, project_id, provider, external_document_id)
);

CREATE INDEX IF NOT EXISTS external_documents_kb_idx
    ON knowledge_control.external_documents(knowledge_base_id, updated_at DESC);
