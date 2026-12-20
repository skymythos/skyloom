-- 只记录升级前任务的转交回执；原请求、执行状态和结果仍保留用于审计。
CREATE TABLE IF NOT EXISTS workspace_agent_repository_clone_cutovers (
    user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    started_at timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE workspace_agent_repository_clone_jobs
    ADD COLUMN IF NOT EXISTS migrated_at timestamptz,
    ADD COLUMN IF NOT EXISTS migrated_state text NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS workspace_agent_repository_clone_handoff_idx
    ON workspace_agent_repository_clone_jobs(user_id, migrated_at)
    WHERE project_id <> '' AND (migrated_at IS NULL OR migrated_state = 'running');

-- 与转交短事务共用用户锁，封住不认识 migrated_at 的旧二进制。
-- trigger 内的 volatile 查询在等待用户锁之后读取最新已提交的迁移事实。
CREATE OR REPLACE FUNCTION workspace_agent_guard_clone_cutover() RETURNS trigger
LANGUAGE plpgsql VOLATILE AS $$
BEGIN
    IF NEW.project_id = '' THEN
        RETURN NEW;
    END IF;
    IF TG_OP = 'UPDATE' THEN
        IF OLD.state <> 'queued' OR NEW.state <> 'running' THEN
            RETURN NEW;
        END IF;
    END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended('repository-clone-cutover:' || NEW.user_id::text, 0));
    IF EXISTS (SELECT 1 FROM workspace_agent_repository_clone_cutovers WHERE user_id = NEW.user_id) THEN
        RAISE EXCEPTION USING ERRCODE = '55000', MESSAGE = 'legacy repository clone queue transferred to Sandbox';
    END IF;
    RETURN NEW;
END $$;

DO $$ BEGIN
    CREATE TRIGGER workspace_agent_repository_clone_cutover_guard
        BEFORE INSERT OR UPDATE ON workspace_agent_repository_clone_jobs
        FOR EACH ROW EXECUTE FUNCTION workspace_agent_guard_clone_cutover();
EXCEPTION WHEN duplicate_object THEN NULL;
END $$;
