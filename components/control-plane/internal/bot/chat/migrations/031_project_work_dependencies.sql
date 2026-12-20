-- 每次领取只修改调度水位，不修改 WorkItem 的业务版本。
-- 按组织/用户/Workspace/Project 轮转；依赖图和版本仍存在派发文档中。
CREATE TABLE IF NOT EXISTS workspace_agent_project_dispatch_fairness (
 scope jsonb PRIMARY KEY,
 last_served_at timestamptz NOT NULL
);
