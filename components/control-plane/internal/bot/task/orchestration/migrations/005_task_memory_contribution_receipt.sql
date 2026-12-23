ALTER TABLE task_memory_contribution_outbox
    ADD COLUMN IF NOT EXISTS receipt jsonb NOT NULL DEFAULT '{}'::jsonb;

ALTER TABLE task_memory_contribution_outbox
    ADD COLUMN IF NOT EXISTS retry_key text NULL;
