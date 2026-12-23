-- 已升级的约束不能在启动重放时被 038 临时收窄，否则存量 .github 行会阻断启动。
DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'workspace_agent_repository_clone_jobs'::regclass
          AND conname = 'workspace_agent_repository_clone_jobs_path_check'
          AND obj_description(oid, 'pg_constraint') = 'repository-directory-names-039'
    ) THEN
        RETURN;
    END IF;

    -- 保留旧任务的单段路径；新绑定用固定 hash 父目录隔离同名仓库，不搬迁已有数据。
    ALTER TABLE workspace_agent_repository_clone_jobs
        DROP CONSTRAINT IF EXISTS workspace_agent_repository_clone_jobs_path_check,
        DROP CONSTRAINT IF EXISTS workspace_agent_repository_clone_jobs_destination_key_check,
        ADD CONSTRAINT workspace_agent_repository_clone_jobs_path_check CHECK (
            path ~ '^repositories/[^/]+$'
            OR path ~ '^repositories/repo-[0-9a-f]{16}/[A-Za-z0-9][A-Za-z0-9._-]{0,127}$'
        ),
        ADD CONSTRAINT workspace_agent_repository_clone_jobs_destination_key_check
            CHECK (length(destination_key) BETWEEN 1 AND 150);
END $$;
