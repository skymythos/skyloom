-- 控制面每次启动都会重放迁移；保留已有克隆任务及已建立的目标约束。
ALTER TABLE workspace_agent_repository_clone_jobs
    ALTER COLUMN conversation_id DROP NOT NULL,
    ADD COLUMN IF NOT EXISTS project_id text NOT NULL DEFAULT '';

ALTER TABLE workspace_agent_repository_clone_jobs
    ADD COLUMN IF NOT EXISTS machine_id text NOT NULL DEFAULT '';

DO $$ BEGIN
    ALTER TABLE workspace_agent_repository_clone_jobs
        ADD CONSTRAINT workspace_agent_repository_clone_target_ck
        CHECK ((conversation_id IS NOT NULL AND project_id = '') OR (conversation_id IS NULL AND project_id <> ''));
EXCEPTION
    WHEN duplicate_object THEN NULL;
END $$;

CREATE UNIQUE INDEX IF NOT EXISTS workspace_agent_repository_clone_project_request_uq
    ON workspace_agent_repository_clone_jobs(user_id, workspace_id, project_id, machine_id, request_id)
    WHERE project_id <> '';

CREATE UNIQUE INDEX IF NOT EXISTS workspace_agent_repository_clone_project_active_destination_uq
    ON workspace_agent_repository_clone_jobs(user_id, workspace_id, project_id, machine_id, destination_key)
    WHERE project_id <> '' AND state IN ('queued','running');
