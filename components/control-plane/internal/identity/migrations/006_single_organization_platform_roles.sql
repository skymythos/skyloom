ALTER TABLE organization_memberships DROP CONSTRAINT IF EXISTS organization_memberships_role_check;

UPDATE organization_memberships SET role='admin' WHERE role='organization_admin';
UPDATE organization_memberships SET role='member' WHERE role='organization_member';

ALTER TABLE organization_memberships ADD CONSTRAINT organization_memberships_role_check
    CHECK (role IN ('admin','operations','member'));

-- Fusion is an install-scoped product: exactly one Organization owns all
-- Workspaces. The bootstrap migration creates that row; this index prevents a
-- second authority from being introduced by an old API or concurrent replica.
CREATE UNIQUE INDEX IF NOT EXISTS one_organization_per_installation ON organizations ((true));
