DO $$ BEGIN
    IF EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'workspace_agent_action_proposals_kind_check'
          AND conrelid = 'workspace_agent_action_proposals'::regclass
          AND pg_get_constraintdef(oid) NOT LIKE '%employee.create%'
    ) THEN
        ALTER TABLE workspace_agent_action_proposals
            DROP CONSTRAINT workspace_agent_action_proposals_kind_check;
        ALTER TABLE workspace_agent_action_proposals
            ADD CONSTRAINT workspace_agent_action_proposals_kind_check
            CHECK (kind IN ('task.create', 'development_environment.create', 'employee.create'));
    END IF;
END $$;
