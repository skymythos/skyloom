-- Agent Cowork 例行任务 (P4): one named cron schedule per row, owned by one
-- assistant. Kubernetes owns the clock; this table is the desired state the
-- reconciler renders into CronJobs. Replay-safe: Migrate runs on every boot.
CREATE TABLE IF NOT EXISTS agent_cowork_routines (
    id text PRIMARY KEY CHECK (id LIKE 'acr-%'),
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE RESTRICT,
    -- Deleting an assistant deletes its schedules: a CronJob firing for a
    -- vanished assistant has no execution identity and no delivery chat.
    agent_cowork_id text NOT NULL REFERENCES agent_coworks(id) ON DELETE CASCADE,
    name text NOT NULL CHECK (name <> '' AND length(name) <= 128),
    description text NOT NULL DEFAULT '',
    cron text NOT NULL CHECK (cron <> ''),
    timezone text NOT NULL CHECK (timezone <> ''),
    -- 'prompt' is reserved for the scheduled-Turn mode of a later work package;
    -- the CHECK keeps unknown values out of the table meanwhile.
    mode text NOT NULL DEFAULT 'flow' CHECK (mode IN ('flow', 'prompt')),
    definition_id text NOT NULL DEFAULT '',
    inputs jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(inputs) = 'object'),
    external_chat_id text NOT NULL CHECK (external_chat_id <> ''),
    external_thread_id text NOT NULL DEFAULT '',
    enabled boolean NOT NULL DEFAULT true,
    last_run_at timestamptz NULL,
    next_run_at timestamptz NULL,
    last_status text NOT NULL DEFAULT '',
    last_failure text NOT NULL DEFAULT '',
    -- schedule_generation names what the cluster should run; applied_* record
    -- what it last accepted. They are deliberately separate from revision so a
    -- rename does not churn cluster objects.
    schedule_generation bigint NOT NULL DEFAULT 1 CHECK (schedule_generation > 0),
    applied_generation bigint NOT NULL DEFAULT 0 CHECK (applied_generation >= 0),
    applied_suspended boolean NOT NULL DEFAULT false,
    revision bigint NOT NULL CHECK (revision > 0),
    created_by uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    updated_by uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    UNIQUE (agent_cowork_id, name),
    -- A flow routine must name a definition; a prompt routine must not.
    CONSTRAINT agent_cowork_routines_mode_target_check
        CHECK ((mode = 'flow' AND definition_id <> '') OR (mode = 'prompt' AND definition_id = ''))
);
CREATE INDEX IF NOT EXISTS agent_cowork_routines_assistant_idx
    ON agent_cowork_routines(agent_cowork_id, lower(name), id);
CREATE INDEX IF NOT EXISTS agent_cowork_routines_workspace_idx
    ON agent_cowork_routines(workspace_id, id);
-- The reconcile claim scans only rows whose cluster state is stale.
CREATE INDEX IF NOT EXISTS agent_cowork_routines_reconcile_idx
    ON agent_cowork_routines(updated_at)
    WHERE applied_generation <> schedule_generation OR applied_suspended = enabled;
