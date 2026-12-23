-- 添加只保存候选、不执行资源创建的提案类型。
ALTER TABLE workspace_agent_action_proposals
    DROP CONSTRAINT workspace_agent_action_proposals_kind_check;
ALTER TABLE workspace_agent_action_proposals
    ADD CONSTRAINT workspace_agent_action_proposals_kind_check
    CHECK (kind IN ('task.create', 'development_environment.create', 'employee.create', 'asset.publish', 'resource.create'));
