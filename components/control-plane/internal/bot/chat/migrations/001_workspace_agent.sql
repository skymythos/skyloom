CREATE TABLE IF NOT EXISTS workspace_agent_turns (
    id text PRIMARY KEY,
    conversation_id text NOT NULL REFERENCES workspace_chat_conversations(id) ON DELETE CASCADE,
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    message_id text NOT NULL REFERENCES workspace_chat_messages(id) ON DELETE RESTRICT,
    personal_memory_snapshot_id text NOT NULL,
    personal_memory_snapshot_sha256 char(64) NOT NULL CHECK (personal_memory_snapshot_sha256 ~ '^[0-9a-f]{64}$'),
    request_sha256 char(64) NOT NULL CHECK (request_sha256 ~ '^[0-9a-f]{64}$'),
    status text NOT NULL CHECK (status IN ('queued', 'running', 'succeeded', 'failed')),
    revision bigint NOT NULL CHECK (revision > 0),
    next_event_sequence bigint NOT NULL CHECK (next_event_sequence > 0),
    failure_code text NOT NULL DEFAULT '',
    failure_message text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    completed_at timestamptz NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS workspace_agent_turns_one_active_conversation_idx
    ON workspace_agent_turns (conversation_id)
    WHERE status = 'running';
CREATE INDEX IF NOT EXISTS workspace_agent_turns_conversation_idx
    ON workspace_agent_turns (conversation_id, created_at, id);

CREATE TABLE IF NOT EXISTS workspace_agent_events (
    turn_id text NOT NULL REFERENCES workspace_agent_turns(id) ON DELETE CASCADE,
    sequence bigint NOT NULL CHECK (sequence > 0),
    type text NOT NULL,
    payload jsonb NOT NULL DEFAULT '{}'::jsonb,
    occurred_at timestamptz NOT NULL,
    PRIMARY KEY (turn_id, sequence)
);

CREATE TABLE IF NOT EXISTS workspace_agent_turn_jobs (
    run_id text PRIMARY KEY,
    turn_id text NOT NULL UNIQUE REFERENCES workspace_agent_turns(id) ON DELETE CASCADE,
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    idempotency_key text NOT NULL,
    request_sha256 char(64) NOT NULL CHECK (request_sha256 ~ '^[0-9a-f]{64}$'),
    state text NOT NULL CHECK (state IN ('queued', 'leased', 'succeeded', 'failed')),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    available_at timestamptz NOT NULL DEFAULT now(),
    lease_owner text NULL,
    lease_token text NULL,
    lease_until timestamptz NULL,
    checkpoint jsonb NOT NULL DEFAULT '{}'::jsonb,
    failure_code text NOT NULL DEFAULT '',
    failure_message text NOT NULL DEFAULT '',
    accepted_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz NULL,
    CONSTRAINT workspace_agent_turn_jobs_idempotency_unique UNIQUE (workspace_id, user_id, idempotency_key),
    CONSTRAINT workspace_agent_turn_jobs_lease_shape CHECK (
        (state = 'leased' AND lease_owner IS NOT NULL AND lease_token IS NOT NULL AND lease_until IS NOT NULL)
        OR (state <> 'leased' AND lease_owner IS NULL AND lease_token IS NULL AND lease_until IS NULL)
    ),
    CONSTRAINT workspace_agent_turn_jobs_terminal_shape CHECK (
        (state IN ('succeeded', 'failed') AND completed_at IS NOT NULL)
        OR (state IN ('queued', 'leased') AND completed_at IS NULL)
    )
);
CREATE INDEX IF NOT EXISTS workspace_agent_turn_jobs_claim_idx
    ON workspace_agent_turn_jobs (available_at, accepted_at, run_id)
    WHERE state IN ('queued', 'leased');
