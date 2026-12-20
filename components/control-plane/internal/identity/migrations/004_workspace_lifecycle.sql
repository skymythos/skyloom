ALTER TABLE workspaces ADD COLUMN IF NOT EXISTS region text NOT NULL DEFAULT 'default';
ALTER TABLE workspaces ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'active';
ALTER TABLE workspaces DROP CONSTRAINT IF EXISTS workspaces_status_check;
ALTER TABLE workspaces ADD CONSTRAINT workspaces_status_check CHECK (status IN ('active','archived'));
ALTER TABLE workspaces ADD COLUMN IF NOT EXISTS revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0);
ALTER TABLE workspaces ADD COLUMN IF NOT EXISTS updated_at timestamptz;
UPDATE workspaces SET updated_at=created_at WHERE updated_at IS NULL;
ALTER TABLE workspaces ALTER COLUMN updated_at SET NOT NULL;
ALTER TABLE workspaces ADD COLUMN IF NOT EXISTS archived_at timestamptz NULL;
