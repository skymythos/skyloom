ALTER TABLE sandbox_provider_instances ADD COLUMN IF NOT EXISTS e2b_config jsonb NOT NULL DEFAULT '{}'::jsonb;
