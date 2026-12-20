CREATE SCHEMA IF NOT EXISTS connector_broker;

CREATE TABLE IF NOT EXISTS connector_broker.source_snapshots (
    task_id text NOT NULL,
    source_id text NOT NULL,
    provider text NOT NULL CHECK (provider IN ('lark','slack')),
    connection_id text NOT NULL,
    grant_revision bigint NOT NULL CHECK (grant_revision > 0),
    external_document_id text NOT NULL,
    canonical_url text NOT NULL,
    external_revision text NOT NULL DEFAULT '',
    title text NOT NULL,
    markdown text NOT NULL,
    sha256 text NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    actor_id text NOT NULL,
    frozen_at timestamptz NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    PRIMARY KEY (task_id, source_id)
);
CREATE INDEX IF NOT EXISTS source_snapshots_actor_idx ON connector_broker.source_snapshots(actor_id, frozen_at DESC);
