-- 工作台仅保存已观察到的读取投影；Runner的执行、交付与验收权威不迁入PG。
CREATE TABLE IF NOT EXISTS workspace_agent_project_workbenches (
 id text PRIMARY KEY,
 target jsonb NOT NULL,
 snapshot jsonb,
 version bigint NOT NULL DEFAULT 0,
 sequence bigint NOT NULL DEFAULT 0,
 retained_after bigint NOT NULL DEFAULT 0,
 source_cursor bigint NOT NULL DEFAULT 0,
 dispatch_cursor bigint NOT NULL DEFAULT 0,
 signature text NOT NULL DEFAULT '',
 refreshed_at timestamptz NOT NULL DEFAULT 'epoch'
);
CREATE INDEX IF NOT EXISTS workspace_agent_project_workbench_due
 ON workspace_agent_project_workbenches(refreshed_at,id);
CREATE TABLE IF NOT EXISTS workspace_agent_project_workbench_events (
 scope_id text NOT NULL REFERENCES workspace_agent_project_workbenches(id) ON DELETE CASCADE,
 sequence bigint NOT NULL,
 cause text NOT NULL,
 document jsonb NOT NULL,
 PRIMARY KEY(scope_id,sequence),
 UNIQUE(scope_id,cause)
);
-- 派发源事件同业务文档提交，轮询/续租不产生事件；公共载荷不包含模型或凭据。
CREATE TABLE IF NOT EXISTS workspace_agent_project_dispatch_events (
 sequence bigserial PRIMARY KEY,
 scope jsonb NOT NULL,
 operation_id text NOT NULL,
 revision bigint NOT NULL,
 document jsonb NOT NULL,
 UNIQUE(operation_id,revision)
);
CREATE INDEX IF NOT EXISTS workspace_agent_project_dispatch_event_scope
 ON workspace_agent_project_dispatch_events(scope,sequence);
CREATE OR REPLACE FUNCTION workspace_agent_project_dispatch_event() RETURNS trigger AS $$
DECLARE o jsonb; event_scope jsonb;
BEGIN
 IF TG_OP = 'UPDATE' AND OLD.revision = NEW.revision THEN RETURN NEW; END IF;
 o := NEW.document->'operation';
 event_scope := jsonb_build_array(o->>'organizationId',o->>'userId',o->>'workspaceId',o->>'projectId',o->>'parentConversationId');
 INSERT INTO workspace_agent_project_dispatch_events(scope,operation_id,revision,document)
 VALUES(event_scope,NEW.id,NEW.revision,jsonb_build_object(
  'schemaVersion',1,'eventId',concat('dispatch:',NEW.id,':',NEW.revision),'type',concat('dispatch.',NEW.phase),
  'workspaceId',o->>'workspaceId','projectId',o->>'projectId','parentConversationId',o->>'parentConversationId',
  'threadId',o->>'threadId','workItemId',o->>'workItemId','turnId',o->>'turnId',
  'executionGeneration',COALESCE((o->>'executionGeneration')::bigint,0),
  'occurredAt',CASE WHEN NEW.phase='accepted' AND NULLIF(NEW.document->>'acceptedAt','0001-01-01T00:00:00Z') IS NOT NULL
    THEN NEW.document->'acceptedAt' ELSE o->'updatedAt' END,
  'causationId',concat('dispatch:',NEW.id,':',NEW.revision)))
 ON CONFLICT(operation_id,revision) DO NOTHING;
 RETURN NEW;
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS workspace_agent_project_dispatch_event ON workspace_agent_project_dispatches;
CREATE TRIGGER workspace_agent_project_dispatch_event AFTER INSERT OR UPDATE ON workspace_agent_project_dispatches
 FOR EACH ROW EXECUTE FUNCTION workspace_agent_project_dispatch_event();
