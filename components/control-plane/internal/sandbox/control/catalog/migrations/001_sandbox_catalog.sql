CREATE TABLE IF NOT EXISTS sandbox_provider_definitions (
    id text PRIMARY KEY,
    name text NOT NULL,
    protocol_versions jsonb NOT NULL,
    features jsonb NOT NULL,
    artifact_kinds jsonb NOT NULL,
    platforms jsonb NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_by text NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS sandbox_provider_instances (
    id text PRIMARY KEY,
    provider_id text NOT NULL REFERENCES sandbox_provider_definitions(id),
    endpoint text NOT NULL,
    region text NOT NULL,
    credential_ref text NOT NULL,
    protocol_versions jsonb NOT NULL,
    features jsonb NOT NULL,
    artifact_kinds jsonb NOT NULL,
    platforms jsonb NOT NULL,
    runner_access_modes jsonb NOT NULL,
    state text NOT NULL CHECK (state IN ('enabled', 'draining', 'disabled')),
    capacity text NOT NULL CHECK (capacity IN ('available', 'constrained', 'exhausted', 'unknown')),
    retry_after_seconds bigint NOT NULL CHECK (retry_after_seconds >= 0),
    revision bigint NOT NULL CHECK (revision > 0),
    updated_by text NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS sandbox_template_releases (
    id text NOT NULL,
    version text NOT NULL,
    provider_id text NOT NULL REFERENCES sandbox_provider_definitions(id),
    artifact jsonb NOT NULL,
    platforms jsonb NOT NULL,
    required_features jsonb NOT NULL,
    published_by text NOT NULL,
    published_at timestamptz NOT NULL,
    PRIMARY KEY (id, version)
);

CREATE TABLE IF NOT EXISTS workspace_sandbox_policies (
    workspace_id text PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
    allowed_instances jsonb NOT NULL,
    allowed_templates jsonb NOT NULL,
    default_instance_id text NOT NULL,
    default_template jsonb NOT NULL,
    required_features jsonb NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_by text NOT NULL,
    updated_at timestamptz NOT NULL
);
