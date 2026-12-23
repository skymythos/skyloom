ALTER TABLE workspace_agent_turns DROP CONSTRAINT IF EXISTS workspace_agent_turns_status_check;
ALTER TABLE workspace_agent_turns ADD CONSTRAINT workspace_agent_turns_status_check
    CHECK (status IN ('queued', 'running', 'succeeded', 'failed', 'canceled'));

ALTER TABLE workspace_agent_turn_jobs DROP CONSTRAINT IF EXISTS workspace_agent_turn_jobs_state_check;
ALTER TABLE workspace_agent_turn_jobs ADD CONSTRAINT workspace_agent_turn_jobs_state_check
    CHECK (state IN ('queued', 'leased', 'succeeded', 'failed', 'canceled'));

ALTER TABLE workspace_agent_turn_jobs DROP CONSTRAINT IF EXISTS workspace_agent_turn_jobs_terminal_shape;
ALTER TABLE workspace_agent_turn_jobs ADD CONSTRAINT workspace_agent_turn_jobs_terminal_shape CHECK (
    (state IN ('succeeded', 'failed', 'canceled') AND completed_at IS NOT NULL)
    OR (state IN ('queued', 'leased') AND completed_at IS NULL)
);
