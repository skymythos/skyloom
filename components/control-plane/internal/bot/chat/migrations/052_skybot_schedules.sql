ALTER TABLE workspace_agent_turns
    ADD COLUMN IF NOT EXISTS suppress_memory_capture BOOLEAN NOT NULL DEFAULT FALSE;

CREATE TABLE IF NOT EXISTS skybot_schedules (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL,
    workspace_id TEXT NOT NULL,
    project_id TEXT NOT NULL DEFAULT '',
    conversation_id TEXT NOT NULL DEFAULT '',
    name TEXT NOT NULL,
    schedule_kind TEXT NOT NULL DEFAULT 'recurring' CHECK (schedule_kind IN ('once', 'recurring')),
    status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'paused', 'completed', 'deleted')),
    cron_expr TEXT NOT NULL DEFAULT '',
    run_at TIMESTAMPTZ,
    until_at TIMESTAMPTZ,
    schedule_spec_json JSONB,
    timezone TEXT NOT NULL DEFAULT 'UTC',
    prompt TEXT NOT NULL,
    session_mode TEXT NOT NULL DEFAULT 'fresh' CHECK (session_mode IN ('thread', 'fresh')),
    auto_archive BOOLEAN NOT NULL DEFAULT FALSE,
    action_mode TEXT NOT NULL DEFAULT 'automatic' CHECK (action_mode IN ('automatic', 'smart_approval', 'confirm_each')),
    max_duration_seconds INT CHECK (max_duration_seconds IS NULL OR max_duration_seconds >= 60),
    model_authored_prompt BOOLEAN NOT NULL DEFAULT FALSE,
    completed_reason TEXT NOT NULL DEFAULT '',
    runtime_id TEXT NOT NULL DEFAULT '',
    model_gateway_id TEXT NOT NULL DEFAULT '',
    model_id TEXT NOT NULL DEFAULT '',
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    generation BIGINT NOT NULL DEFAULT 1 CHECK (generation > 0),
    grace_seconds INT NOT NULL DEFAULT 60 CHECK (grace_seconds >= 60),
    retention_keep_runs INT NOT NULL DEFAULT 5 CHECK (retention_keep_runs >= 1),
    capture_memory BOOLEAN NOT NULL DEFAULT FALSE,
    next_run_at TIMESTAMPTZ,
    last_run_at TIMESTAMPTZ,
    last_status TEXT NOT NULL DEFAULT '',
    last_error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at TIMESTAMPTZ,
    CONSTRAINT skybot_schedules_kind_target_chk CHECK (
        (schedule_kind = 'once' AND run_at IS NOT NULL)
        OR (schedule_kind = 'recurring' AND length(trim(cron_expr)) > 0)
    )
);

CREATE INDEX IF NOT EXISTS idx_skybot_schedules_due
    ON skybot_schedules (next_run_at)
    WHERE enabled = TRUE AND status = 'active' AND deleted_at IS NULL AND next_run_at IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_skybot_schedules_owner
    ON skybot_schedules (user_id, workspace_id, created_at DESC)
    WHERE deleted_at IS NULL;

CREATE TABLE IF NOT EXISTS skybot_schedule_runs (
    id TEXT PRIMARY KEY,
    schedule_id TEXT NOT NULL REFERENCES skybot_schedules(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL,
    workspace_id TEXT NOT NULL,
    generation BIGINT NOT NULL CHECK (generation > 0),
    idempotency_key TEXT NOT NULL UNIQUE,
    scheduled_for TIMESTAMPTZ NOT NULL,
    collapsed_count INT NOT NULL DEFAULT 0 CHECK (collapsed_count >= 0),
    status TEXT NOT NULL CHECK (status IN ('claimed', 'waking', 'running', 'completed', 'failed', 'skipped_running', 'skipped_stale')),
    conversation_id TEXT NOT NULL DEFAULT '',
    turn_id TEXT NOT NULL DEFAULT '',
    sandbox_generation BIGINT NOT NULL DEFAULT 0 CHECK (sandbox_generation >= 0),
    last_heartbeat_at TIMESTAMPTZ,
    outcome TEXT NOT NULL DEFAULT 'none' CHECK (outcome IN ('none', 'finding', 'no_update', 'failed')),
    triage_state TEXT NOT NULL DEFAULT 'none' CHECK (triage_state IN ('none', 'pending_review', 'read', 'archived')),
    inbox_title TEXT NOT NULL DEFAULT '',
    inbox_summary TEXT NOT NULL DEFAULT '',
    read_at TIMESTAMPTZ,
    archived_at TIMESTAMPTZ,
    error_code TEXT NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    started_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_skybot_schedule_runs_schedule
    ON skybot_schedule_runs (schedule_id, started_at DESC);

CREATE INDEX IF NOT EXISTS idx_skybot_schedule_runs_inflight
    ON skybot_schedule_runs (schedule_id)
    WHERE status IN ('claimed', 'waking', 'running');

CREATE INDEX IF NOT EXISTS idx_skybot_schedule_runs_active_reconcile
    ON skybot_schedule_runs (status, last_heartbeat_at)
    WHERE status IN ('waking', 'running');

CREATE INDEX IF NOT EXISTS idx_skybot_schedule_runs_triage
    ON skybot_schedule_runs (workspace_id, user_id, triage_state, started_at DESC)
    WHERE triage_state IN ('pending_review', 'read', 'archived');

CREATE INDEX IF NOT EXISTS idx_skybot_schedule_runs_unread
    ON skybot_schedule_runs (workspace_id, user_id, schedule_id)
    WHERE triage_state = 'pending_review' AND read_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_skybot_schedule_runs_conv_unread
    ON skybot_schedule_runs (workspace_id, user_id, conversation_id)
    WHERE triage_state = 'pending_review' AND read_at IS NULL AND conversation_id <> '';
