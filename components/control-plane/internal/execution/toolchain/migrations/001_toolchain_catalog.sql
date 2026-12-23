CREATE TABLE IF NOT EXISTS toolchain_releases (
 id text PRIMARY KEY, kind text NOT NULL, version text NOT NULL, platform text NOT NULL,
 runner_image_digest text NOT NULL, activation jsonb NOT NULL,
 published_by text NOT NULL, published_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS dependency_source_profiles (
 id text PRIMARY KEY, name text NOT NULL, endpoints jsonb NOT NULL, public_fallback boolean NOT NULL,
 credential_ref text NOT NULL, ca_ref text NOT NULL, revision bigint NOT NULL CHECK (revision > 0),
 updated_by text NOT NULL, updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS workspace_toolchain_policies (
 workspace_id text PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
 allowed_release_ids jsonb NOT NULL, defaults jsonb NOT NULL,
 source_profile_id text NOT NULL REFERENCES dependency_source_profiles(id),
 revision bigint NOT NULL CHECK (revision > 0), updated_by text NOT NULL, updated_at timestamptz NOT NULL
);
