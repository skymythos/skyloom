-- 拓宽新绑定的叶名称；保留全部旧单段路径、原行与 destination_key 的 150 字符边界。
ALTER TABLE workspace_agent_repository_clone_jobs
    DROP CONSTRAINT IF EXISTS workspace_agent_repository_clone_jobs_path_check,
    DROP CONSTRAINT IF EXISTS workspace_agent_repository_clone_jobs_destination_key_check,
    ADD CONSTRAINT workspace_agent_repository_clone_jobs_path_check CHECK (
        path ~ '^repositories/[^/]+$'
        OR (
            path ~ '^repositories/repo-[0-9a-f]{16}/[A-Za-z0-9._-]{1,128}$'
            AND split_part(path, '/', 3) NOT IN ('.', '..', '.git', '.fusion')
        )
    ),
    ADD CONSTRAINT workspace_agent_repository_clone_jobs_destination_key_check
        CHECK (length(destination_key) BETWEEN 1 AND 150);

-- 038 在全量重放时通过此标记保留已经升级的约束；039 自身仍可幂等执行。
COMMENT ON CONSTRAINT workspace_agent_repository_clone_jobs_path_check
    ON workspace_agent_repository_clone_jobs IS 'repository-directory-names-039';
