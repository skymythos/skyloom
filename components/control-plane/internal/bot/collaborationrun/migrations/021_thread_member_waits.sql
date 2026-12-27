BEGIN;
SELECT pg_advisory_xact_lock(hashtext('fusion:collaborationrun:migrate'));
CREATE TABLE IF NOT EXISTS collaboration_thread_member_waits (
    wait_id text PRIMARY KEY CHECK (wait_id <> ''),
    parent_root_id text NOT NULL DEFAULT '',
    thread_execution_id text NOT NULL DEFAULT '',
    member_root_id text NOT NULL REFERENCES collaboration_roots(id),
    activation_id text NOT NULL DEFAULT '',
    owner_user_id text NOT NULL CHECK (owner_user_id <> ''),
    workspace_id text NOT NULL CHECK (workspace_id <> ''),
    parent_conversation_id text NOT NULL DEFAULT '',
    conversation_id text NOT NULL CHECK (conversation_id <> ''),
    source_turn_id text NOT NULL DEFAULT '',
    turn_id text NOT NULL CHECK (turn_id <> ''),
    work_item_id text NOT NULL DEFAULT '',
    execution_generation bigint NOT NULL DEFAULT 0 CHECK (execution_generation >= 0),
    requirements_revision bigint NOT NULL DEFAULT 0 CHECK (requirements_revision >= 0),
    wait_round integer NOT NULL DEFAULT 1 CHECK (wait_round >= 1),
    no_progress_wakes integer NOT NULL DEFAULT 0 CHECK (no_progress_wakes >= 0),
    wake_revision integer NOT NULL DEFAULT 0 CHECK (wake_revision >= 0),
    invocation_ids jsonb NOT NULL DEFAULT '[]',
    continuation_id text NOT NULL DEFAULT '',
    resume_turn_id text NOT NULL DEFAULT '',
    resume_execution_id text NOT NULL DEFAULT '',
    state text NOT NULL CHECK (state IN ('waiting','resuming','resumed','expired','cancelled')),
    last_error text NOT NULL DEFAULT '',
    deadline_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE(owner_user_id,workspace_id,conversation_id,turn_id)
);
CREATE INDEX IF NOT EXISTS collaboration_thread_member_waits_parent_open
    ON collaboration_thread_member_waits(parent_root_id) WHERE parent_root_id <> '' AND state IN ('waiting','resuming');
CREATE INDEX IF NOT EXISTS collaboration_thread_member_waits_member_open
    ON collaboration_thread_member_waits(member_root_id) WHERE state IN ('waiting','resuming');
CREATE TABLE IF NOT EXISTS collaboration_thread_wait_consumptions (
    wait_id text NOT NULL REFERENCES collaboration_thread_member_waits(wait_id),
    delegation_id text NOT NULL CHECK (delegation_id <> ''),
    result_seq text NOT NULL CHECK (result_seq <> ''),
    wake_revision integer NOT NULL CHECK (wake_revision >= 1),
    continuation_id text NOT NULL CHECK (continuation_id <> ''),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY(wait_id,delegation_id,result_seq)
);
CREATE TABLE IF NOT EXISTS collaboration_thread_wait_wakes (
    wait_id text NOT NULL REFERENCES collaboration_thread_member_waits(wait_id),
    wake_revision integer NOT NULL CHECK (wake_revision >= 1),
    continuation_id text NOT NULL UNIQUE CHECK (continuation_id <> ''),
    resume_turn_id text NOT NULL DEFAULT '',
    state text NOT NULL CHECK (state IN ('resuming','resumed','cancelled')),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY(wait_id,wake_revision)
);
COMMIT;
