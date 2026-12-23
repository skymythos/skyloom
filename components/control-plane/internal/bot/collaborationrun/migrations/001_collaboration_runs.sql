-- Durable state for automatic role-Bot collaboration. No foreign keys point at
-- other domains: identity, chat, release and machine facts are proven by ports
-- at admission time and frozen here as plain values.

CREATE TABLE IF NOT EXISTS collaboration_policy_heads (
    organization_id text NOT NULL,
    workspace_id text NOT NULL,
    version bigint NOT NULL CHECK (version > 0),
    PRIMARY KEY (organization_id, workspace_id)
);

CREATE TABLE IF NOT EXISTS collaboration_policy_versions (
    organization_id text NOT NULL,
    workspace_id text NOT NULL,
    version bigint NOT NULL CHECK (version > 0),
    enabled boolean NOT NULL,
    max_concurrency integer NOT NULL CHECK (max_concurrency BETWEEN 1 AND 64),
    max_total_delegations integer NOT NULL CHECK (max_total_delegations BETWEEN 1 AND 1024),
    max_depth integer NOT NULL CHECK (max_depth = 1),
    max_rework_per_task integer NOT NULL CHECK (max_rework_per_task BETWEEN 0 AND 8),
    max_continuations integer NOT NULL CHECK (max_continuations BETWEEN 1 AND 1024),
    max_total_tokens bigint NOT NULL CHECK (max_total_tokens BETWEEN 1 AND 1000000000000000),
    max_total_cost_micros bigint NOT NULL CHECK (max_total_cost_micros BETWEEN 1 AND 1000000000000000),
    currency text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    root_ttl_seconds integer NOT NULL CHECK (root_ttl_seconds BETWEEN 1 AND 604800),
    reserve_tokens bigint NOT NULL CHECK (reserve_tokens >= 1 AND reserve_tokens <= max_total_tokens),
    reserve_cost_micros bigint NOT NULL CHECK (reserve_cost_micros >= 1 AND reserve_cost_micros <= max_total_cost_micros),
    window_max_roots integer NOT NULL CHECK (window_max_roots BETWEEN 1 AND 100000),
    window_max_delegations integer NOT NULL CHECK (window_max_delegations >= max_total_delegations AND window_max_delegations <= 1000000),
    window_max_tokens bigint NOT NULL CHECK (window_max_tokens >= max_total_tokens AND window_max_tokens <= 1000000000000000),
    window_max_cost_micros bigint NOT NULL CHECK (window_max_cost_micros >= max_total_cost_micros AND window_max_cost_micros <= 1000000000000000),
    updated_by text NOT NULL CHECK (updated_by <> ''),
    created_at timestamptz NOT NULL,
    PRIMARY KEY (organization_id, workspace_id, version),
    CHECK (max_concurrency <= max_total_delegations)
);

CREATE TABLE IF NOT EXISTS collaboration_roots (
    id text PRIMARY KEY CHECK (id <> ''),
    organization_id text NOT NULL CHECK (organization_id <> ''),
    workspace_id text NOT NULL CHECK (workspace_id <> ''),
    conversation_id text NOT NULL CHECK (conversation_id <> ''),
    owner_user_id text NOT NULL CHECK (owner_user_id <> ''),
    root_request_key text NOT NULL CHECK (root_request_key <> ''),
    proof_digest text NOT NULL CHECK (proof_digest <> ''),
    source_kind text NOT NULL CHECK (source_kind IN ('web_turn', 'im_message')),
    source_turn_id text NOT NULL CHECK (source_turn_id <> ''),
    source_message_id text NOT NULL CHECK (source_message_id <> ''),
    coordinator_id text NOT NULL CHECK (coordinator_id <> ''),
    project_authority text NOT NULL CHECK (project_authority IN ('conversation_workspace', 'execution_project')),
    project_id text NOT NULL CHECK (project_id <> ''),
    audience_kind text NOT NULL CHECK (audience_kind IN ('direct', 'group')),
    audience_id text NOT NULL CHECK (audience_id <> ''),
    policy_version bigint NOT NULL CHECK (policy_version > 0),
    max_concurrency integer NOT NULL CHECK (max_concurrency >= 1),
    max_total_delegations integer NOT NULL CHECK (max_total_delegations >= 1),
    max_depth integer NOT NULL CHECK (max_depth = 1),
    max_rework_per_task integer NOT NULL CHECK (max_rework_per_task >= 0),
    max_continuations integer NOT NULL CHECK (max_continuations >= 1),
    max_total_tokens bigint NOT NULL CHECK (max_total_tokens >= 1),
    max_total_cost_micros bigint NOT NULL CHECK (max_total_cost_micros >= 1),
    currency text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    root_ttl_seconds integer NOT NULL CHECK (root_ttl_seconds >= 1),
    reserve_tokens bigint NOT NULL CHECK (reserve_tokens >= 1),
    reserve_cost_micros bigint NOT NULL CHECK (reserve_cost_micros >= 1),
    window_max_roots integer NOT NULL CHECK (window_max_roots >= 1),
    window_max_delegations integer NOT NULL CHECK (window_max_delegations >= 1),
    window_max_tokens bigint NOT NULL CHECK (window_max_tokens >= 1),
    window_max_cost_micros bigint NOT NULL CHECK (window_max_cost_micros >= 1),
    deadline_at timestamptz NOT NULL,
    admitted_count integer NOT NULL DEFAULT 0 CHECK (admitted_count >= 0),
    active_count integer NOT NULL DEFAULT 0 CHECK (active_count >= 0),
    continuation_count integer NOT NULL DEFAULT 0 CHECK (continuation_count >= 0),
    reserved_tokens bigint NOT NULL DEFAULT 0 CHECK (reserved_tokens >= 0),
    settled_tokens bigint NOT NULL DEFAULT 0 CHECK (settled_tokens >= 0),
    overage_tokens bigint NOT NULL DEFAULT 0 CHECK (overage_tokens >= 0),
    reserved_cost_micros bigint NOT NULL DEFAULT 0 CHECK (reserved_cost_micros >= 0),
    settled_cost_micros bigint NOT NULL DEFAULT 0 CHECK (settled_cost_micros >= 0),
    overage_cost_micros bigint NOT NULL DEFAULT 0 CHECK (overage_cost_micros >= 0),
    admission_blocked boolean NOT NULL DEFAULT false,
    block_reason text NOT NULL DEFAULT '',
    state text NOT NULL CHECK (state IN ('active', 'cancelling', 'completed', 'failed', 'cancelled', 'expired')),
    stop_kind text NOT NULL DEFAULT '' CHECK (stop_kind IN ('', 'cancel', 'expire', 'revoke')),
    stop_reason text NOT NULL DEFAULT '',
    authority_checked_at timestamptz NOT NULL,
    revision bigint NOT NULL DEFAULT 1 CHECK (revision >= 1),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    terminal_at timestamptz,
    CHECK (admitted_count <= max_total_delegations),
    CHECK (active_count <= max_concurrency),
    CHECK (active_count <= admitted_count),
    CHECK (continuation_count <= max_continuations),
    -- Overage is recorded, never erased: a root that consumed more than its
    -- budget is only representable while admission_blocked is set.
    CHECK (admission_blocked OR reserved_tokens + settled_tokens <= max_total_tokens),
    CHECK (admission_blocked OR reserved_cost_micros + settled_cost_micros <= max_total_cost_micros),
    CHECK (overage_tokens <= settled_tokens),
    CHECK (overage_cost_micros <= settled_cost_micros),
    CHECK (overage_tokens = 0 AND overage_cost_micros = 0 OR admission_blocked),
    CHECK ((state IN ('active', 'cancelling')) = (terminal_at IS NULL)),
    CHECK (state <> 'cancelling' OR stop_kind <> ''),
    CHECK (state NOT IN ('completed', 'failed', 'cancelled', 'expired') OR active_count = 0)
);

CREATE UNIQUE INDEX IF NOT EXISTS collaboration_roots_request_key
    ON collaboration_roots (organization_id, root_request_key);
-- A cancelling root still occupies the conversation until it has drained.
CREATE UNIQUE INDEX IF NOT EXISTS collaboration_roots_one_active
    ON collaboration_roots (organization_id, conversation_id) WHERE state IN ('active', 'cancelling');
CREATE INDEX IF NOT EXISTS collaboration_roots_deadline
    ON collaboration_roots (deadline_at) WHERE state = 'active';
CREATE INDEX IF NOT EXISTS collaboration_roots_authority
    ON collaboration_roots (authority_checked_at) WHERE state = 'active';

CREATE TABLE IF NOT EXISTS collaboration_participants (
    root_id text NOT NULL REFERENCES collaboration_roots (id) ON DELETE CASCADE,
    session_id text NOT NULL CHECK (session_id <> ''),
    agent_id text NOT NULL CHECK (agent_id <> ''),
    release_id text NOT NULL CHECK (release_id <> ''),
    release_version text NOT NULL CHECK (release_version <> ''),
    release_digest text NOT NULL CHECK (release_digest <> ''),
    owner_user_id text NOT NULL CHECK (owner_user_id <> ''),
    organization_id text NOT NULL CHECK (organization_id <> ''),
    workspace_id text NOT NULL CHECK (workspace_id <> ''),
    project_authority text NOT NULL CHECK (project_authority IN ('conversation_workspace', 'execution_project')),
    project_id text NOT NULL CHECK (project_id <> ''),
    exec_kind text NOT NULL CHECK (exec_kind IN ('development_environment', 'personal_machine')),
    exec_id text NOT NULL CHECK (exec_id <> ''),
    exec_generation bigint NOT NULL CHECK (exec_generation >= 1),
    audience_digest text NOT NULL CHECK (audience_digest <> ''),
    PRIMARY KEY (root_id, session_id),
    UNIQUE (root_id, agent_id)
);

CREATE TABLE IF NOT EXISTS collaboration_delegations (
    id text PRIMARY KEY CHECK (id <> '' AND length(id) <= 200),
    root_id text NOT NULL REFERENCES collaboration_roots (id) ON DELETE CASCADE,
    task_id text NOT NULL CHECK (task_id <> ''),
    kind text NOT NULL CHECK (kind IN ('delegate', 'rework')),
    rework_of text REFERENCES collaboration_delegations (id),
    depth integer NOT NULL CHECK (depth = 1),
    coordinator_id text NOT NULL CHECK (coordinator_id <> ''),
    target_session_id text NOT NULL CHECK (target_session_id <> ''),
    target_agent_id text NOT NULL CHECK (target_agent_id <> ''),
    request_digest text NOT NULL CHECK (request_digest <> ''),
    input_sha256 text NOT NULL CHECK (input_sha256 <> ''),
    state text NOT NULL CHECK (state IN ('admitted', 'dispatching', 'accepted', 'waiting_input', 'cancelling', 'unknown', 'succeeded', 'failed', 'cancelled', 'expired', 'abandoned')),
    slot_held boolean NOT NULL,
    fence bigint NOT NULL CHECK (fence >= 1),
    lease_owner text NOT NULL DEFAULT '',
    lease_until timestamptz NOT NULL,
    execution_id text NOT NULL DEFAULT '',
    completion_id text,
    wait_seq integer NOT NULL DEFAULT 0 CHECK (wait_seq >= 0),
    exec_kind text NOT NULL CHECK (exec_kind IN ('development_environment', 'personal_machine')),
    exec_id text NOT NULL CHECK (exec_id <> ''),
    exec_generation bigint NOT NULL CHECK (exec_generation >= 1),
    reserved_tokens bigint NOT NULL CHECK (reserved_tokens >= 0),
    reserved_cost_micros bigint NOT NULL CHECK (reserved_cost_micros >= 0),
    settled_tokens bigint NOT NULL DEFAULT 0 CHECK (settled_tokens >= 0),
    settled_cost_micros bigint NOT NULL DEFAULT 0 CHECK (settled_cost_micros >= 0),
    overage_tokens bigint NOT NULL DEFAULT 0 CHECK (overage_tokens >= 0),
    overage_cost_micros bigint NOT NULL DEFAULT 0 CHECK (overage_cost_micros >= 0),
    usage_known boolean NOT NULL DEFAULT false,
    -- Raw execution report, kept verbatim (never clamped or discarded) so a
    -- different currency or out-of-range number can be reconciled later.
    reported_tokens bigint,
    reported_cost_micros bigint,
    reported_currency text NOT NULL DEFAULT '',
    usage_anomaly text NOT NULL DEFAULT '',
    cancel_requested_at timestamptz,
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    last_error text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    terminal_at timestamptz,
    FOREIGN KEY (root_id, target_session_id) REFERENCES collaboration_participants (root_id, session_id),
    CHECK (target_agent_id <> coordinator_id),
    CHECK (slot_held = (state IN ('admitted', 'dispatching', 'accepted', 'waiting_input', 'cancelling', 'unknown'))),
    CHECK ((state IN ('succeeded', 'failed', 'cancelled', 'expired', 'abandoned')) = (terminal_at IS NOT NULL)),
    -- A settled row no longer holds a reservation; a live row has settled nothing.
    CHECK (slot_held OR reserved_tokens = 0 AND reserved_cost_micros = 0),
    CHECK (NOT slot_held OR settled_tokens = 0 AND settled_cost_micros = 0),
    CHECK (overage_tokens <= settled_tokens AND overage_cost_micros <= settled_cost_micros),
    CHECK (state NOT IN ('succeeded', 'failed', 'cancelled', 'expired') OR completion_id IS NOT NULL),
    CHECK (kind = 'delegate' AND rework_of IS NULL OR kind = 'rework' AND rework_of IS NOT NULL)
);

CREATE UNIQUE INDEX IF NOT EXISTS collaboration_delegations_completion
    ON collaboration_delegations (root_id, completion_id) WHERE completion_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS collaboration_delegations_rework
    ON collaboration_delegations (rework_of) WHERE rework_of IS NOT NULL;
CREATE INDEX IF NOT EXISTS collaboration_delegations_root
    ON collaboration_delegations (root_id, task_id);
CREATE INDEX IF NOT EXISTS collaboration_delegations_lease
    ON collaboration_delegations (lease_until) WHERE slot_held;

CREATE TABLE IF NOT EXISTS collaboration_continuations (
    id text PRIMARY KEY CHECK (id <> ''),
    root_id text NOT NULL REFERENCES collaboration_roots (id) ON DELETE CASCADE,
    digest text NOT NULL CHECK (digest <> ''),
    state text NOT NULL CHECK (state IN ('submitting', 'submitted', 'suppressed')),
    fence bigint NOT NULL CHECK (fence >= 1),
    lease_owner text NOT NULL DEFAULT '',
    lease_until timestamptz NOT NULL,
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    turn_ref text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE INDEX IF NOT EXISTS collaboration_continuations_pending
    ON collaboration_continuations (lease_until) WHERE state = 'submitting';

-- One result feeds at most one continuation. result_key is the delegation's
-- completion ID, or an input-required marker with the wait sequence.
CREATE TABLE IF NOT EXISTS collaboration_continuation_items (
    continuation_id text NOT NULL REFERENCES collaboration_continuations (id) ON DELETE CASCADE,
    delegation_id text NOT NULL REFERENCES collaboration_delegations (id),
    result_key text NOT NULL CHECK (result_key <> ''),
    PRIMARY KEY (delegation_id, result_key)
);

CREATE TABLE IF NOT EXISTS collaboration_window_usage (
    scope_kind text NOT NULL CHECK (scope_kind IN ('owner', 'conversation')),
    scope_id text NOT NULL CHECK (scope_id <> ''),
    window_start timestamptz NOT NULL,
    roots integer NOT NULL DEFAULT 0 CHECK (roots >= 0),
    delegations integer NOT NULL DEFAULT 0 CHECK (delegations >= 0),
    reserved_tokens bigint NOT NULL DEFAULT 0 CHECK (reserved_tokens >= 0),
    reserved_cost_micros bigint NOT NULL DEFAULT 0 CHECK (reserved_cost_micros >= 0),
    PRIMARY KEY (scope_kind, scope_id, window_start)
);

-- The cost unit of a window scope is fixed by its first use and never changes:
-- there is no conversion source, so a policy or workspace with another currency
-- is refused instead of being added to (or resetting) the same window.
CREATE TABLE IF NOT EXISTS collaboration_window_units (
    scope_kind text NOT NULL CHECK (scope_kind IN ('owner', 'conversation')),
    scope_id text NOT NULL CHECK (scope_id <> ''),
    currency text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    established_at timestamptz NOT NULL,
    PRIMARY KEY (scope_kind, scope_id)
);

CREATE TABLE IF NOT EXISTS collaboration_outbox (
    id bigserial PRIMARY KEY,
    root_id text NOT NULL,
    delegation_id text NOT NULL DEFAULT '',
    event_key text NOT NULL CHECK (event_key <> ''),
    event_type text NOT NULL CHECK (event_type <> ''),
    payload jsonb NOT NULL DEFAULT '{}'::jsonb,
    fence bigint NOT NULL DEFAULT 0,
    lease_owner text NOT NULL DEFAULT '',
    lease_until timestamptz NOT NULL,
    attempts integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL,
    published_at timestamptz,
    UNIQUE (root_id, event_key)
);

CREATE INDEX IF NOT EXISTS collaboration_outbox_pending
    ON collaboration_outbox (lease_until) WHERE published_at IS NULL;
