CREATE TABLE IF NOT EXISTS console_state_metadata (
    singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
    epoch text NOT NULL,
    config_revision bigint NOT NULL DEFAULT 1 CHECK(config_revision > 0)
);
CREATE TABLE IF NOT EXISTS console_state_topics (
    topic text PRIMARY KEY,
    scope_kind text NOT NULL CHECK(scope_kind IN ('user','user_workspace','workspace','global')),
    mode text NOT NULL DEFAULT 'legacy' CHECK(mode IN ('legacy','notification'))
);
ALTER TABLE console_state_topics ADD COLUMN IF NOT EXISTS enabled boolean NOT NULL DEFAULT true;
ALTER TABLE console_state_topics ADD COLUMN IF NOT EXISTS producer_ready boolean NOT NULL DEFAULT false;
CREATE TABLE IF NOT EXISTS console_state_versions (
    topic text NOT NULL REFERENCES console_state_topics(topic),
    user_id text NOT NULL DEFAULT '',
    workspace_id text NOT NULL DEFAULT '',
    version bigint NOT NULL CHECK(version > 0),
    PRIMARY KEY(topic,user_id,workspace_id)
);
CREATE TABLE IF NOT EXISTS console_state_observations (
    topic text NOT NULL REFERENCES console_state_topics(topic),
    user_id text NOT NULL DEFAULT '',
    workspace_id text NOT NULL DEFAULT '',
    digest text NOT NULL,
    PRIMARY KEY(topic,user_id,workspace_id)
);
INSERT INTO console_state_topics(topic,scope_kind) VALUES
('environment.personal','user'),('chat.projects','user_workspace'),
('chat.conversations','user_workspace'),('chat.threads','user_workspace'),
('chat.roles','user_workspace'),('tasks.summary','workspace'),
('serverless.functions','workspace')
ON CONFLICT(topic) DO NOTHING;

-- 版本与业务写在同一事务：ROLLBACK 会撤销水位，NOTIFY 也只在 COMMIT 后送达。
CREATE OR REPLACE FUNCTION console_state_mark(topic_name text, owner_id text, workspace text)
RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO console_state_versions(topic,user_id,workspace_id,version)
    VALUES(topic_name,owner_id,workspace,1)
    ON CONFLICT(topic,user_id,workspace_id) DO UPDATE SET version=console_state_versions.version+1;
    PERFORM pg_notify('fusion_console_state','');
END $$;

-- 忽略各表明确列出的心跳字段；未列出的新增业务字段默认纳入失效，避免静默漏通知。
CREATE OR REPLACE FUNCTION console_state_row_changed() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE value jsonb; old_value jsonb; ignored text[]; owner_id text; workspace text;
BEGIN
    ignored := string_to_array(TG_ARGV[2],',');
    IF TG_OP = 'UPDATE' AND (to_jsonb(NEW)-ignored) IS NOT DISTINCT FROM (to_jsonb(OLD)-ignored) THEN
        RETURN NEW;
    END IF;
    IF TG_OP = 'DELETE' THEN value := to_jsonb(OLD); ELSE value := to_jsonb(NEW); END IF;
    owner_id := CASE WHEN TG_ARGV[1] IN ('user','user_workspace') THEN value->>'user_id' ELSE '' END;
    workspace := CASE WHEN TG_ARGV[1] IN ('workspace','user_workspace') THEN value->>'workspace_id' ELSE '' END;
    PERFORM console_state_mark(TG_ARGV[0],owner_id,workspace);
    IF TG_OP = 'UPDATE' THEN
        old_value := to_jsonb(OLD);
        IF (old_value->>'user_id',old_value->>'workspace_id') IS DISTINCT FROM (value->>'user_id',value->>'workspace_id') THEN
            PERFORM console_state_mark(TG_ARGV[0],
                CASE WHEN TG_ARGV[1] IN ('user','user_workspace') THEN old_value->>'user_id' ELSE '' END,
                CASE WHEN TG_ARGV[1] IN ('workspace','user_workspace') THEN old_value->>'workspace_id' ELSE '' END);
        END IF;
    END IF;
    RETURN NULL;
END $$;

CREATE OR REPLACE FUNCTION console_state_modes_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.mode IS DISTINCT FROM NEW.mode OR OLD.enabled IS DISTINCT FROM NEW.enabled
       OR OLD.producer_ready IS DISTINCT FROM NEW.producer_ready THEN
        UPDATE console_state_metadata SET config_revision=config_revision+1 WHERE singleton;
        PERFORM pg_notify('fusion_console_state','');
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS console_state_modes_changed ON console_state_topics;
CREATE TRIGGER console_state_modes_changed AFTER UPDATE ON console_state_topics
FOR EACH ROW EXECUTE FUNCTION console_state_modes_changed();
