CREATE TABLE IF NOT EXISTS user_personal_development_environments (
    id text PRIMARY KEY,
    user_id uuid NOT NULL UNIQUE REFERENCES users(id) ON DELETE RESTRICT,
    handle text NOT NULL UNIQUE,
    name text NOT NULL,
    size text NOT NULL,
    image text NOT NULL,
    image_template_id text NOT NULL,
    operating_system text NOT NULL,
    cpu_millis integer NOT NULL CHECK (cpu_millis > 0),
    memory_mib integer NOT NULL CHECK (memory_mib > 0),
    runtime_revision text NOT NULL,
    template_ref text NOT NULL,
    agent_cli_plan_json jsonb NOT NULL,
    agent_cli_statuses_json jsonb NOT NULL,
    pvc_name text NOT NULL UNIQUE,
    pvc_uid text NOT NULL UNIQUE,
    pvc_size_gib integer NOT NULL CHECK (pvc_size_gib > 0),
    storage_class_name text NOT NULL,
    desired_state text NOT NULL,
    observed_state text NOT NULL,
    idle_timeout_seconds bigint NULL CHECK (idle_timeout_seconds > 0),
    last_activity_at timestamptz NOT NULL,
    lease_count integer NOT NULL CHECK (lease_count >= 0),
    deleted_at timestamptz NULL,
    purge_after timestamptz NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    backup_status text NOT NULL,
    legacy_migration_status text NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CHECK (
        (deleted_at IS NULL AND purge_after IS NULL)
        OR (deleted_at IS NOT NULL AND purge_after IS NOT NULL AND purge_after > deleted_at)
    )
);

CREATE INDEX IF NOT EXISTS user_personal_development_environments_purge_idx
    ON user_personal_development_environments(purge_after)
    WHERE deleted_at IS NOT NULL;
