-- 工作身份和投递意图属于控制面；Thread/Turn 的权威仍在个人 Runner。
CREATE TABLE IF NOT EXISTS workspace_agent_project_work_items (
 work_key text PRIMARY KEY,
 operation_id text NOT NULL
);
CREATE TABLE IF NOT EXISTS workspace_agent_project_dispatches (
 id text PRIMARY KEY,
 work_key text NOT NULL,
 request_sha256 text NOT NULL,
 revision bigint NOT NULL,
 document jsonb NOT NULL,
 phase text NOT NULL,
 fence bigint NOT NULL DEFAULT 0,
 lease_until timestamptz,
 available_at timestamptz NOT NULL DEFAULT now()
);
-- 每个意图自身也是唯一 outbox 记录，不维护第二份可漂移的阶段状态。
CREATE INDEX IF NOT EXISTS workspace_agent_project_dispatch_due ON workspace_agent_project_dispatches(available_at)
 WHERE phase NOT IN ('awaiting_approval','settled','cancelled','rejected','planned');
