DELETE FROM skill_workspace_drafts WHERE scope = 'self' OR id LIKE 'self:%' OR draft->>'scope' = 'self';

ALTER TABLE skill_workspace_drafts DROP CONSTRAINT IF EXISTS skill_workspace_drafts_scope_check;
ALTER TABLE skill_workspace_drafts ADD CONSTRAINT skill_workspace_drafts_scope_check
    CHECK (scope IN ('public', 'workspace_private'));
ALTER TABLE skill_workspace_drafts DROP CONSTRAINT IF EXISTS skill_workspace_scope_workspace;
ALTER TABLE skill_workspace_drafts ADD CONSTRAINT skill_workspace_scope_workspace
    CHECK (scope = 'public' OR (scope = 'workspace_private' AND workspace_id IS NOT NULL));
ALTER TABLE skill_workspace_drafts DROP CONSTRAINT IF EXISTS skill_workspace_active_identity;
ALTER TABLE skill_workspace_drafts ADD CONSTRAINT skill_workspace_active_identity
    CHECK (id NOT LIKE 'self:%' AND draft->>'scope' IS NOT DISTINCT FROM scope);

DROP INDEX IF EXISTS skill_workspace_identity;
CREATE UNIQUE INDEX skill_workspace_identity
    ON skill_workspace_drafts(scope, COALESCE(workspace_id, ''), name);
