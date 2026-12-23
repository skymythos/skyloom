CREATE TABLE IF NOT EXISTS skybot_personal_runners (
    owner_id TEXT PRIMARY KEY,
    pairing_hash BYTEA UNIQUE,
    pairing_expires_at TIMESTAMPTZ,
    device_id TEXT UNIQUE,
    token_hash BYTEA UNIQUE,
    seen_at TIMESTAMPTZ,
    connected BOOLEAN NOT NULL DEFAULT FALSE,
    models JSONB NOT NULL DEFAULT '[]',
    public_error TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS skybot_personal_jobs (
    id TEXT PRIMARY KEY,
    owner_id TEXT NOT NULL REFERENCES skybot_personal_runners(owner_id) ON DELETE CASCADE,
    device_id TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('connect','disconnect','inference')),
    workspace_id TEXT NOT NULL DEFAULT '',
    idempotency_key TEXT NOT NULL DEFAULT '',
    request_digest BYTEA,
    usage TEXT NOT NULL DEFAULT '',
    runtime TEXT NOT NULL DEFAULT '',
    model TEXT NOT NULL DEFAULT '',
    prompt TEXT NOT NULL DEFAULT '',
    state TEXT NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','running','canceling','finished')),
    result JSONB,
    queued_until TIMESTAMPTZ NOT NULL,
    lease_until TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    finished_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS skybot_personal_jobs_dispatch_idx
    ON skybot_personal_jobs(owner_id, device_id, created_at)
    WHERE state <> 'finished';

CREATE UNIQUE INDEX IF NOT EXISTS skybot_personal_jobs_running_idx
    ON skybot_personal_jobs(device_id)
    WHERE state IN ('running','canceling');

CREATE INDEX IF NOT EXISTS skybot_personal_jobs_finished_idx
    ON skybot_personal_jobs(finished_at)
    WHERE state = 'finished';

CREATE UNIQUE INDEX IF NOT EXISTS skybot_personal_jobs_request_idx
    ON skybot_personal_jobs(owner_id, workspace_id, usage, idempotency_key)
    WHERE idempotency_key <> '';
