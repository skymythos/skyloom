ALTER TABLE workflow_stage_definitions
    ADD COLUMN IF NOT EXISTS scope TEXT NOT NULL DEFAULT 'workspace_private'
    CHECK (scope IN ('workspace_private', 'public'));
