ALTER TABLE serverless_functions
    ADD COLUMN IF NOT EXISTS runtime_size text NOT NULL DEFAULT 'standard';
