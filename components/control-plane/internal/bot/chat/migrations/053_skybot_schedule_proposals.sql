-- 添加定时任务创建/修改的草稿确认提案类型。
ALTER TABLE workspace_agent_action_proposals
    DROP CONSTRAINT workspace_agent_action_proposals_kind_check;
ALTER TABLE workspace_agent_action_proposals
    ADD CONSTRAINT workspace_agent_action_proposals_kind_check
    CHECK (kind IN ('task.create', 'development_environment.create', 'employee.create', 'asset.publish', 'resource.create', 'skybot_schedule.upsert'));
