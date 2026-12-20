-- Organization slugs are stable URL path segments and may use DNS-style dots.
-- Rebuild the replayable CHECK so existing installations receive the same
-- contract as fresh databases.
ALTER TABLE organizations DROP CONSTRAINT IF EXISTS organizations_slug_check;
ALTER TABLE organizations ADD CONSTRAINT organizations_slug_check
    CHECK (slug ~ '^[a-z0-9][a-z0-9.-]{1,62}[a-z0-9]$');
