ALTER TABLE workspace_model_purpose_selections
    DROP CONSTRAINT IF EXISTS workspace_model_purpose_selections_purpose_check;
ALTER TABLE workspace_model_purpose_selections
    ADD CONSTRAINT workspace_model_purpose_selections_purpose_check
    CHECK (purpose IN ('workspace-agent', 'execution-default'));
