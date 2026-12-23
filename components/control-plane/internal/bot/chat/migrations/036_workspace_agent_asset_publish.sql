-- 加性扩展确认动作类型；既有提案、决策与回执保持不变。
DO $$ BEGIN
    IF EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'workspace_agent_action_proposals_kind_check'
          AND conrelid = 'workspace_agent_action_proposals'::regclass
          AND pg_get_constraintdef(oid) NOT LIKE '%asset.publish%'
    ) THEN
        ALTER TABLE workspace_agent_action_proposals
            DROP CONSTRAINT workspace_agent_action_proposals_kind_check;
        ALTER TABLE workspace_agent_action_proposals
            ADD CONSTRAINT workspace_agent_action_proposals_kind_check
            CHECK (kind IN ('task.create', 'development_environment.create', 'employee.create', 'asset.publish'));
    END IF;
END $$;
