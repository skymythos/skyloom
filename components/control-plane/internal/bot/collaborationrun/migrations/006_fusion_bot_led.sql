-- Fusion Bot 主导协作的加法迁移。旧行保持 contract_version=1，收尾仍能看见新的 pending 表。
-- 本文件每次启动都会执行，所有语句必须可重复。
BEGIN;
SELECT pg_advisory_xact_lock(hashtext('fusion:collaborationrun:fusion-bot-led'));

ALTER TABLE collaboration_roots
    ADD COLUMN IF NOT EXISTS contract_version integer NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS requirement_revision bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS participant_set_revision bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS coordinator_session_id text NOT NULL DEFAULT '';

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'collaboration_roots_led_contract') THEN
        ALTER TABLE collaboration_roots ADD CONSTRAINT collaboration_roots_led_contract CHECK (
            contract_version IN (1, 2)
            AND requirement_revision >= 1
            AND participant_set_revision >= 1
            AND (contract_version = 1 OR coordinator_session_id <> '')
        );
    END IF;
END $$;

ALTER TABLE collaboration_participants
    ADD COLUMN IF NOT EXISTS binding_revision bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS membership_state text NOT NULL DEFAULT 'active',
    ADD COLUMN IF NOT EXISTS profile_digest text NOT NULL DEFAULT '';

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'collaboration_participants_membership') THEN
        ALTER TABLE collaboration_participants ADD CONSTRAINT collaboration_participants_membership CHECK (
            membership_state IN ('active', 'retiring', 'retired') AND binding_revision >= 1
        );
    END IF;
    IF EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'collaboration_participants_root_id_agent_id_key') THEN
        ALTER TABLE collaboration_participants DROP CONSTRAINT collaboration_participants_root_id_agent_id_key;
    END IF;
END $$;

CREATE UNIQUE INDEX IF NOT EXISTS collaboration_participants_current_slot
    ON collaboration_participants (root_id, agent_id)
    WHERE membership_state IN ('active', 'retiring');

CREATE TABLE IF NOT EXISTS collaboration_enrollment_intents (
    root_id text NOT NULL REFERENCES collaboration_roots (id) ON DELETE CASCADE,
    command_id text NOT NULL CHECK (command_id <> ''),
    agent_id text NOT NULL CHECK (agent_id <> ''),
    release_id text NOT NULL CHECK (release_id <> ''),
    release_digest text NOT NULL CHECK (release_digest <> ''),
    profile_digest text NOT NULL DEFAULT '',
    session_id text NOT NULL DEFAULT '',
    state text NOT NULL CHECK (state IN ('preparing', 'prepared', 'joined', 'blocked', 'cancelled')),
    dispatch_state text NOT NULL CHECK (dispatch_state IN ('none', 'pending', 'admitted', 'rejected')),
    set_revision bigint NOT NULL CHECK (set_revision >= 1),
    content_digest text NOT NULL CHECK (content_digest <> ''),
    reason text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (root_id, command_id)
);

CREATE INDEX IF NOT EXISTS collaboration_enrollment_pending
    ON collaboration_enrollment_intents (root_id)
    WHERE state IN ('preparing', 'prepared') OR (state = 'joined' AND dispatch_state = 'pending');

CREATE TABLE IF NOT EXISTS collaboration_work_changes (
    root_id text NOT NULL REFERENCES collaboration_roots (id) ON DELETE CASCADE,
    command_id text NOT NULL CHECK (command_id <> ''),
    source_kind text NOT NULL CHECK (source_kind IN ('human_direct', 'member_proposal', 'main')),
    actor_user_id text NOT NULL CHECK (actor_user_id <> ''),
    target_session_id text NOT NULL DEFAULT '',
    expected_requirement_revision bigint NOT NULL CHECK (expected_requirement_revision >= 1),
    applied_requirement_revision bigint NOT NULL DEFAULT 0,
    content_digest text NOT NULL CHECK (content_digest <> ''),
    state text NOT NULL CHECK (state IN ('applied', 'conflict')),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (root_id, command_id)
);

CREATE TABLE IF NOT EXISTS collaboration_work_notices (
    root_id text NOT NULL REFERENCES collaboration_roots (id) ON DELETE CASCADE,
    command_id text NOT NULL CHECK (command_id <> ''),
    kind text NOT NULL CHECK (kind IN ('change', 'enrollment')),
    state text NOT NULL CHECK (state IN ('pending', 'handled')),
    requirement_revision bigint NOT NULL CHECK (requirement_revision >= 1),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (root_id, command_id)
);

CREATE INDEX IF NOT EXISTS collaboration_work_notices_pending
    ON collaboration_work_notices (root_id) WHERE state = 'pending';

CREATE TABLE IF NOT EXISTS collaboration_review_receipts (
    id text PRIMARY KEY CHECK (id <> ''),
    root_id text NOT NULL REFERENCES collaboration_roots (id) ON DELETE CASCADE,
    delegation_id text NOT NULL CHECK (delegation_id <> ''),
    requirement_revision bigint NOT NULL CHECK (requirement_revision >= 1),
    artifact_digest text NOT NULL CHECK (artifact_digest <> ''),
    commit_sha text NOT NULL DEFAULT '',
    conclusion text NOT NULL CHECK (conclusion <> ''),
    evidence_ref text NOT NULL DEFAULT '',
    tested boolean NOT NULL DEFAULT false,
    current_validity text NOT NULL CHECK (current_validity IN ('current', 'stale')),
    created_at timestamptz NOT NULL,
    UNIQUE (root_id, delegation_id, requirement_revision, artifact_digest)
);

CREATE TABLE IF NOT EXISTS collaboration_deliveries (
    root_id text PRIMARY KEY REFERENCES collaboration_roots (id) ON DELETE CASCADE,
    requirement_revision bigint NOT NULL CHECK (requirement_revision >= 1),
    artifact_digest text NOT NULL CHECK (artifact_digest <> ''),
    review_receipt_id text NOT NULL DEFAULT '',
    tested boolean NOT NULL DEFAULT false,
    evidence_note text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS collaboration_channel_participations (
    id text PRIMARY KEY CHECK (id <> ''),
    root_id text NOT NULL REFERENCES collaboration_roots (id) ON DELETE CASCADE,
    owner_user_id text NOT NULL CHECK (owner_user_id <> ''),
    provider text NOT NULL CHECK (provider <> ''),
    installation_key text NOT NULL CHECK (installation_key <> ''),
    connection_id text NOT NULL CHECK (connection_id <> ''),
    external_bot_id text NOT NULL CHECK (external_bot_id <> ''),
    external_chat_id text NOT NULL CHECK (external_chat_id <> ''),
    external_thread_id text NOT NULL DEFAULT '',
    binding_generation bigint NOT NULL CHECK (binding_generation >= 1),
    state text NOT NULL CHECK (state IN ('joining', 'joined', 'internal', 'action_required', 'unavailable')),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    UNIQUE (root_id, connection_id, external_chat_id, external_thread_id)
);

CREATE INDEX IF NOT EXISTS collaboration_channel_participations_lookup
    ON collaboration_channel_participations (owner_user_id, provider, installation_key, external_chat_id, external_thread_id);

CREATE TABLE IF NOT EXISTS collaboration_business_receipts (
    connection_id text NOT NULL CHECK (connection_id <> ''),
    external_event_id text NOT NULL CHECK (external_event_id <> ''),
    owner_user_id text NOT NULL CHECK (owner_user_id <> ''),
    root_id text NOT NULL REFERENCES collaboration_roots (id) ON DELETE CASCADE,
    command_digest text NOT NULL CHECK (command_digest <> ''),
    created_at timestamptz NOT NULL,
    PRIMARY KEY (connection_id, external_event_id)
);

CREATE TABLE IF NOT EXISTS collaboration_share_snapshots (
    id text PRIMARY KEY CHECK (id <> ''),
    command_id text NOT NULL UNIQUE CHECK (command_id <> ''),
    owner_user_id text NOT NULL CHECK (owner_user_id <> ''),
    source_root_id text NOT NULL REFERENCES collaboration_roots (id),
    content_digest text NOT NULL CHECK (content_digest <> ''),
    content_version text NOT NULL CHECK (content_version <> ''),
    target_audience_id text NOT NULL CHECK (target_audience_id <> ''),
    group_root_id text REFERENCES collaboration_roots (id),
    created_at timestamptz NOT NULL
);

COMMIT;
