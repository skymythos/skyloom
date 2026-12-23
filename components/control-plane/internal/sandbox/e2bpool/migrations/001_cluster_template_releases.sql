CREATE TABLE IF NOT EXISTS cluster_template_releases (
    cluster_id TEXT NOT NULL,
    logical_template_key TEXT NOT NULL,
    e2b_template_id TEXT NOT NULL,
    image_digest TEXT NOT NULL,
    state TEXT NOT NULL,
    last_error TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (cluster_id, logical_template_key, image_digest)
);
