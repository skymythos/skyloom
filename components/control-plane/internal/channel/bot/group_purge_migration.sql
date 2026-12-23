CREATE TABLE IF NOT EXISTS lark_bot_chat_lifecycle (
  provider TEXT NOT NULL,
  tenant_id TEXT NOT NULL,
  chat_id TEXT NOT NULL,
  group_chat_id TEXT NOT NULL DEFAULT '',
  namespace_id TEXT NOT NULL DEFAULT '',
  installation_id TEXT NOT NULL DEFAULT '',
  dissolved_at TIMESTAMPTZ,
  bot_purged_at TIMESTAMPTZ,
  completed_at TIMESTAMPTZ,
  PRIMARY KEY(provider,tenant_id,chat_id)
);
CREATE INDEX IF NOT EXISTS lark_bot_pending_group_purges
  ON lark_bot_chat_lifecycle(dissolved_at,provider,tenant_id,chat_id)
  WHERE dissolved_at IS NOT NULL AND completed_at IS NULL;

-- 共享 chat 行锁覆盖内容写事务；解散取得同一行的排他锁，提交后旧 worker 无法写回正文。
CREATE OR REPLACE FUNCTION lark_bot_fence_chat_content() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  identity JSONB;
  old_content JSONB;
  new_content JSONB;
  chat_provider TEXT;
  chat_tenant TEXT;
  chat_name TEXT;
  dissolved TIMESTAMPTZ;
BEGIN
  IF TG_TABLE_NAME = 'lark_bot_events' THEN
    IF NEW.payload = '{}'::jsonb THEN RETURN NEW; END IF;
    identity := NEW.payload;
    chat_provider := identity->>'provider';
    chat_tenant := identity->>'tenantId';
    chat_name := identity->>'chatId';
  ELSIF TG_TABLE_NAME = 'lark_bot_replies' THEN
    chat_provider := NEW.provider;
    chat_tenant := NEW.tenant_id;
    chat_name := COALESCE(NULLIF(NEW.event->>'chatId',''),NEW.session->>'chatId');
  ELSE
    chat_provider := NEW.provider;
    chat_tenant := NEW.tenant_id;
    chat_name := NEW.chat_id;
  END IF;
  IF TG_OP = 'UPDATE' AND TG_TABLE_NAME IN ('lark_bot_jobs','lark_bot_replies') THEN
    old_content := to_jsonb(OLD) - ARRAY['state','attempts','available_at','lease_owner','lease_token','lease_until','updated_at','completed_at','last_error'];
    new_content := to_jsonb(NEW) - ARRAY['state','attempts','available_at','lease_owner','lease_token','lease_until','updated_at','completed_at','last_error'];
    IF old_content = new_content THEN RETURN NEW; END IF;
  END IF;
  IF COALESCE(chat_provider,'') = '' OR COALESCE(chat_tenant,'') = '' OR COALESCE(chat_name,'') = '' THEN
    RAISE EXCEPTION 'bot content requires a chat identity' USING ERRCODE='23514';
  END IF;
  INSERT INTO lark_bot_chat_lifecycle(provider,tenant_id,chat_id)
    VALUES(chat_provider,chat_tenant,chat_name) ON CONFLICT DO NOTHING;
  SELECT dissolved_at INTO dissolved FROM lark_bot_chat_lifecycle
    WHERE provider=chat_provider AND tenant_id=chat_tenant AND chat_id=chat_name FOR SHARE;
  IF dissolved IS NOT NULL THEN
    RAISE EXCEPTION 'bot group chat is dissolved' USING ERRCODE='55000',CONSTRAINT='lark_bot_chat_dissolved';
  END IF;
  RETURN NEW;
END
$$;
DROP TRIGGER IF EXISTS lark_bot_events_chat_fence ON lark_bot_events;
CREATE TRIGGER lark_bot_events_chat_fence BEFORE INSERT OR UPDATE ON lark_bot_events FOR EACH ROW EXECUTE FUNCTION lark_bot_fence_chat_content();
DROP TRIGGER IF EXISTS lark_bot_jobs_chat_fence ON lark_bot_jobs;
CREATE TRIGGER lark_bot_jobs_chat_fence BEFORE INSERT OR UPDATE ON lark_bot_jobs FOR EACH ROW EXECUTE FUNCTION lark_bot_fence_chat_content();
DROP TRIGGER IF EXISTS lark_bot_sessions_chat_fence ON lark_bot_sessions;
CREATE TRIGGER lark_bot_sessions_chat_fence BEFORE INSERT OR UPDATE ON lark_bot_sessions FOR EACH ROW EXECUTE FUNCTION lark_bot_fence_chat_content();
DROP TRIGGER IF EXISTS lark_bot_replies_chat_fence ON lark_bot_replies;
CREATE TRIGGER lark_bot_replies_chat_fence BEFORE INSERT OR UPDATE ON lark_bot_replies FOR EACH ROW EXECUTE FUNCTION lark_bot_fence_chat_content();
DROP TRIGGER IF EXISTS lark_bot_routes_chat_fence ON lark_bot_routes;
CREATE TRIGGER lark_bot_routes_chat_fence BEFORE INSERT OR UPDATE ON lark_bot_routes FOR EACH ROW EXECUTE FUNCTION lark_bot_fence_chat_content();
