-- 旧版曾将个人 Skill 原地改写为工作区 Scope，旧 ID 仍可识别其来源。
DELETE FROM capability_registry_releases AS release
USING capability_registry_capabilities AS capability
WHERE release.capability_id = capability.id AND (capability.scope = 'self' OR capability.id LIKE 'self:%');

DELETE FROM capability_registry_tags AS tag
USING capability_registry_capabilities AS capability
WHERE tag.capability_id = capability.id AND (capability.scope = 'self' OR capability.id LIKE 'self:%');

DELETE FROM capability_registry_capabilities WHERE scope = 'self' OR id LIKE 'self:%';

ALTER TABLE capability_registry_capabilities DROP CONSTRAINT IF EXISTS capability_registry_capabilities_scope_check;
ALTER TABLE capability_registry_capabilities ADD CONSTRAINT capability_registry_capabilities_scope_check
    CHECK (scope IN ('public', 'workspace_private'));
ALTER TABLE capability_registry_capabilities DROP CONSTRAINT IF EXISTS capability_registry_scope_workspace;
ALTER TABLE capability_registry_capabilities ADD CONSTRAINT capability_registry_scope_workspace
    CHECK ((scope = 'public' AND (workspace_id IS NULL OR kind = 'skill')) OR
           (scope = 'workspace_private' AND workspace_id IS NOT NULL));
ALTER TABLE capability_registry_capabilities DROP CONSTRAINT IF EXISTS capability_registry_active_identity;
ALTER TABLE capability_registry_capabilities ADD CONSTRAINT capability_registry_active_identity
    CHECK (id NOT LIKE 'self:%');

DROP INDEX IF EXISTS capability_registry_self_identity;
DROP INDEX IF EXISTS capability_registry_identity;
CREATE UNIQUE INDEX capability_registry_identity
    ON capability_registry_capabilities (scope, COALESCE(workspace_id, ''), kind, name)
    WHERE NOT deleted;
DROP INDEX IF EXISTS capability_registry_kind_name;
CREATE UNIQUE INDEX capability_registry_kind_name
    ON capability_registry_capabilities (kind, name)
    WHERE NOT deleted;
