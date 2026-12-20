-- 个人角色配置与委派版本。配置只保存引用和摘要，不保存 Secret。
-- 本文件每次启动都会执行，所有语句必须可重复。
BEGIN;
SELECT pg_advisory_xact_lock(hashtext('fusion:collaborationrun:role-profile'));

ALTER TABLE collaboration_delegations
    ADD COLUMN IF NOT EXISTS requirement_revision bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS binding_revision bigint NOT NULL DEFAULT 1;

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'collaboration_delegations_versions') THEN
        ALTER TABLE collaboration_delegations ADD CONSTRAINT collaboration_delegations_versions CHECK (
            requirement_revision >= 1 AND binding_revision >= 1
        );
    END IF;
END $$;

CREATE TABLE IF NOT EXISTS role_use_profiles (
    id text PRIMARY KEY CHECK (id <> ''),
    owner_user_id text NOT NULL CHECK (owner_user_id <> ''),
    organization_id text NOT NULL CHECK (organization_id <> ''),
    workspace_id text NOT NULL CHECK (workspace_id <> ''),
    project_id text NOT NULL DEFAULT '',
    agent_id text NOT NULL CHECK (agent_id <> ''),
    release_id text NOT NULL CHECK (release_id <> ''),
    revision bigint NOT NULL CHECK (revision >= 1),
    capability_digest text NOT NULL CHECK (capability_digest <> ''),
    connection_ref text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    UNIQUE (owner_user_id, workspace_id, project_id, agent_id, revision)
);

CREATE INDEX IF NOT EXISTS role_use_profiles_lookup
    ON role_use_profiles (owner_user_id, workspace_id, project_id, agent_id, revision DESC);

COMMIT;
