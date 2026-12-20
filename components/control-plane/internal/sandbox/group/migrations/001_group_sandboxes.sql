CREATE TABLE IF NOT EXISTS group_sandbox_operations (
    group_chat_id TEXT PRIMARY KEY CHECK (group_chat_id <> ''),
    version BIGINT NOT NULL CHECK (version > 0)
);

CREATE TABLE IF NOT EXISTS group_sandboxes (
    group_chat_id TEXT PRIMARY KEY CHECK (group_chat_id <> ''),
    environment_id TEXT NOT NULL UNIQUE CHECK (environment_id <> ''),
    state TEXT NOT NULL CHECK (state IN ('provisioning','running','starting','stopping','sleeping','deleting','destroyed')),
    record JSONB NOT NULL CHECK (jsonb_typeof(record) = 'object'),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
