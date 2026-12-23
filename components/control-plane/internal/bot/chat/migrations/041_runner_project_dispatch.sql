-- 整个主会话一次性选主。存量 PG 历史继续旧协调，新 scope 的阶段和队列只在 Runner。
CREATE TABLE IF NOT EXISTS workspace_agent_project_dispatch_authorities (
 scope_key text PRIMARY KEY,
 owner text NOT NULL CHECK (owner IN ('legacy_pg','runner')),
 document jsonb NOT NULL,
 last_polled_at timestamptz NOT NULL DEFAULT 'epoch'
);
-- 人工决定仍由平台授权；记录绑定稳定工作版本和摘要，不能信任 Runner 自报的批准字段。
CREATE TABLE IF NOT EXISTS workspace_agent_runner_dispatch_decisions (
 id bigserial PRIMARY KEY,
 scope_key text NOT NULL REFERENCES workspace_agent_project_dispatch_authorities(scope_key),
 operation_id text NOT NULL,
 operation_revision bigint NOT NULL,
 request_sha256 text NOT NULL,
 command_key text NOT NULL,
 command_sha256 text NOT NULL,
 decision text NOT NULL CHECK (decision IN ('approve','reject','cancel')),
	 applied boolean NOT NULL DEFAULT false,
 document jsonb NOT NULL,
 UNIQUE(scope_key,command_key)
);
CREATE INDEX IF NOT EXISTS runner_dispatch_decision_latest ON workspace_agent_runner_dispatch_decisions(scope_key,operation_id,id DESC);
-- 不可变授权快照用于核对来源/冻结模型及重试；不更新派发阶段，也不承载调度队列。
CREATE TABLE IF NOT EXISTS workspace_agent_runner_dispatch_registrations (
 scope_key text NOT NULL REFERENCES workspace_agent_project_dispatch_authorities(scope_key),
 operation_id text NOT NULL,
 document jsonb NOT NULL,
 PRIMARY KEY(scope_key,operation_id)
);
CREATE UNIQUE INDEX IF NOT EXISTS project_dispatch_authority_identity
 ON workspace_agent_project_dispatch_authorities((document->>'organizationId'),(document->>'userId'),(document->>'workspaceId'),(document->>'projectId'),(document->>'parentConversationId'));
-- 混合版本期间旧二进制不认识 Go 路由保护，数据库也必须拒绝为已选 Runner 的 scope 新建旧账本。
CREATE OR REPLACE FUNCTION workspace_agent_guard_runner_dispatch() RETURNS trigger AS $$
BEGIN
 IF EXISTS(SELECT 1 FROM workspace_agent_project_dispatch_authorities a
   WHERE a.owner='runner' AND a.document->>'organizationId'=NEW.document->'operation'->>'organizationId'
   AND a.document->>'userId'=NEW.document->'operation'->>'userId'
   AND a.document->>'workspaceId'=NEW.document->'operation'->>'workspaceId'
   AND a.document->>'projectId'=NEW.document->'operation'->>'projectId'
   AND a.document->>'parentConversationId'=NEW.document->'operation'->>'parentConversationId') THEN
  RAISE EXCEPTION 'project dispatch authority belongs to runner' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS workspace_agent_guard_runner_dispatch ON workspace_agent_project_dispatches;
CREATE TRIGGER workspace_agent_guard_runner_dispatch BEFORE INSERT ON workspace_agent_project_dispatches
 FOR EACH ROW EXECUTE FUNCTION workspace_agent_guard_runner_dispatch();
