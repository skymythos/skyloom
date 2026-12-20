CREATE TABLE IF NOT EXISTS identity_links (
    connection_id text NOT NULL,
    provider text NOT NULL,
    issuer text NOT NULL,
    subject text NOT NULL,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (connection_id, provider, issuer, subject)
);

CREATE INDEX IF NOT EXISTS identity_links_user_id_idx ON identity_links(user_id);
