ALTER TABLE task_creation_jobs
    DROP CONSTRAINT IF EXISTS task_creation_jobs_terminal_shape;

ALTER TABLE task_creation_jobs
    DROP CONSTRAINT IF EXISTS task_creation_jobs_state_check;

ALTER TABLE task_creation_jobs
    ADD CONSTRAINT task_creation_jobs_state_check
    CHECK (state IN ('queued', 'leased', 'succeeded', 'failed', 'canceled'));

ALTER TABLE task_creation_jobs
    ADD CONSTRAINT task_creation_jobs_terminal_shape
    CHECK (
        (state IN ('succeeded', 'failed', 'canceled') AND completed_at IS NOT NULL)
        OR
        (state IN ('queued', 'leased') AND completed_at IS NULL)
    );
