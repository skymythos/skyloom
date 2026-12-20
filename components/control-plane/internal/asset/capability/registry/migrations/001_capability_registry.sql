CREATE TABLE IF NOT EXISTS capability_registry_capabilities (
    id TEXT PRIMARY KEY,
    scope TEXT NOT NULL CHECK (scope IN ('public', 'workspace_private')),
    workspace_id TEXT NULL,
    owner_user_id TEXT NOT NULL DEFAULT '',
    kind TEXT NOT NULL CHECK (kind IN ('skill', 'mcp')),
    name TEXT NOT NULL,
    display_name TEXT NOT NULL,
    owner TEXT NOT NULL,
    draft JSONB NULL,
    draft_revision BIGINT NOT NULL DEFAULT 0,
    tag_revision BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT capability_registry_scope_workspace CHECK (
        (scope = 'public' AND (workspace_id IS NULL OR kind = 'skill')) OR
        (scope = 'workspace_private' AND workspace_id IS NOT NULL)
    )
);

ALTER TABLE capability_registry_capabilities ADD COLUMN IF NOT EXISTS owner_user_id TEXT NOT NULL DEFAULT '';
ALTER TABLE capability_registry_capabilities ADD COLUMN IF NOT EXISTS deleted BOOLEAN NOT NULL DEFAULT FALSE;
CREATE TABLE IF NOT EXISTS capability_registry_releases (
    capability_id TEXT NOT NULL REFERENCES capability_registry_capabilities(id) ON DELETE RESTRICT,
    version TEXT NOT NULL,
    sha256 TEXT NOT NULL,
    manifest_sha256 TEXT NOT NULL,
    manifest JSONB NOT NULL,
    size_bytes BIGINT NOT NULL,
    published_at TIMESTAMPTZ NOT NULL,
    deprecated_at TIMESTAMPTZ NULL,
    yanked_at TIMESTAMPTZ NULL,
    PRIMARY KEY (capability_id, version)
);

CREATE TABLE IF NOT EXISTS capability_registry_tags (
    capability_id TEXT NOT NULL REFERENCES capability_registry_capabilities(id) ON DELETE RESTRICT,
    name TEXT NOT NULL,
    version TEXT NOT NULL,
    PRIMARY KEY (capability_id, name)
);

CREATE INDEX IF NOT EXISTS capability_registry_workspace_list
    ON capability_registry_capabilities (workspace_id, kind, name);

-- Platform-owned classification references a published Skill without copying its prompt.
CREATE TABLE IF NOT EXISTS capability_registry_system_skills (
    capability_id TEXT PRIMARY KEY REFERENCES capability_registry_capabilities(id) ON DELETE CASCADE,
    is_system BOOLEAN NOT NULL DEFAULT FALSE,
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    revision BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT capability_registry_system_skill_enabled CHECK (NOT enabled OR is_system)
);

ALTER TABLE capability_registry_capabilities ADD COLUMN IF NOT EXISTS source_revision BIGINT NOT NULL DEFAULT 0;

ALTER TABLE capability_registry_capabilities ADD COLUMN IF NOT EXISTS updated_by TEXT NOT NULL DEFAULT '';
