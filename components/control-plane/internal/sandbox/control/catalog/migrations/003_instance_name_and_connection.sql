ALTER TABLE sandbox_provider_instances ADD COLUMN IF NOT EXISTS display_name text NOT NULL DEFAULT '';
ALTER TABLE sandbox_provider_instances ADD COLUMN IF NOT EXISTS connection_status text NOT NULL DEFAULT 'unknown';
ALTER TABLE sandbox_provider_instances DROP CONSTRAINT IF EXISTS sandbox_provider_instances_connection_status;
ALTER TABLE sandbox_provider_instances ADD CONSTRAINT sandbox_provider_instances_connection_status CHECK (connection_status IN ('mounted', 'registered', 'unknown'));
