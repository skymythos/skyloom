ALTER TABLE chat_sandbox_directory_cache
    ADD COLUMN IF NOT EXISTS project_threads_json JSONB NOT NULL DEFAULT '{}'::jsonb;
