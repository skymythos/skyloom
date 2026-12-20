CREATE TABLE IF NOT EXISTS marketplace_assets (
    id uuid PRIMARY KEY,
    kind text NOT NULL CHECK (kind IN ('flow','worknode','skill','mcp')),
    name text NOT NULL,
    display_name text NOT NULL,
    current_scope text NOT NULL CHECK (current_scope IN ('workspace','public')),
    status text NOT NULL CHECK (status IN ('active','archived','deprecated','yanked','security_revoked')),
    author_user_id uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    origin_workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE RESTRICT,
    maintenance_workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE RESTRICT,
    latest_version text NOT NULL DEFAULT '',
    tag_revision bigint NOT NULL DEFAULT 0 CHECK (tag_revision >= 0),
    revision bigint NOT NULL CHECK (revision > 0),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS marketplace_asset_drafts (
    asset_id uuid PRIMARY KEY REFERENCES marketplace_assets(id) ON DELETE CASCADE,
    content jsonb NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_by uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    updated_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS marketplace_asset_releases (
    id uuid PRIMARY KEY,
    asset_id uuid NOT NULL REFERENCES marketplace_assets(id) ON DELETE RESTRICT,
    version text NOT NULL,
    scope text NOT NULL CHECK (scope IN ('workspace','public')),
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE RESTRICT,
    content jsonb NOT NULL,
    digest text NOT NULL CHECK (digest ~ '^[0-9a-f]{64}$'),
    notes text NOT NULL,
    published_by uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    published_at timestamptz NOT NULL,
    UNIQUE(asset_id,version)
);
CREATE INDEX IF NOT EXISTS marketplace_asset_releases_asset_idx ON marketplace_asset_releases(asset_id,published_at,version);

CREATE TABLE IF NOT EXISTS marketplace_asset_maintainers (
    asset_id uuid NOT NULL REFERENCES marketplace_assets(id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    granted_by uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    granted_at timestamptz NOT NULL,
    PRIMARY KEY(asset_id,user_id)
);

CREATE TABLE IF NOT EXISTS marketplace_asset_aliases (
    scope text NOT NULL CHECK (scope IN ('workspace','public')),
    subject_id text NOT NULL,
    kind text NOT NULL CHECK (kind IN ('flow','worknode','skill','mcp')),
    name text NOT NULL,
    asset_id uuid NOT NULL REFERENCES marketplace_assets(id) ON DELETE RESTRICT,
    is_authority boolean NOT NULL,
    created_at timestamptz NOT NULL,
    PRIMARY KEY(scope,subject_id,kind,name)
);
CREATE INDEX IF NOT EXISTS marketplace_asset_aliases_asset_idx ON marketplace_asset_aliases(asset_id,is_authority);
CREATE UNIQUE INDEX IF NOT EXISTS marketplace_asset_one_authority_alias ON marketplace_asset_aliases(asset_id) WHERE is_authority;

CREATE TABLE IF NOT EXISTS marketplace_asset_events (
    id uuid PRIMARY KEY,
    asset_id uuid NOT NULL REFERENCES marketplace_assets(id) ON DELETE RESTRICT,
    action text NOT NULL,
    actor_user_id uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    revision bigint NOT NULL CHECK (revision > 0),
    details jsonb NOT NULL DEFAULT '{}'::jsonb,
    occurred_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS marketplace_asset_events_asset_idx ON marketplace_asset_events(asset_id,occurred_at,id);
