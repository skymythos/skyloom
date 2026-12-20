ALTER TABLE sandbox_provider_instances ADD COLUMN IF NOT EXISTS cpu_budget_millis bigint NOT NULL DEFAULT 0;
ALTER TABLE sandbox_provider_instances ADD COLUMN IF NOT EXISTS memory_budget_mib bigint NOT NULL DEFAULT 0;
ALTER TABLE sandbox_provider_instances ADD COLUMN IF NOT EXISTS connection_token_ciphertext text NOT NULL DEFAULT '';
ALTER TABLE sandbox_provider_instances DROP CONSTRAINT IF EXISTS sandbox_provider_instances_budget_nonnegative;
ALTER TABLE sandbox_provider_instances ADD CONSTRAINT sandbox_provider_instances_budget_nonnegative CHECK (cpu_budget_millis >= 0 AND memory_budget_mib >= 0);

CREATE TABLE IF NOT EXISTS sandbox_resource_reservations (
    provider_instance_id text NOT NULL,
    identity text NOT NULL,
    cpu_millis bigint NOT NULL CHECK (cpu_millis >= 0),
    memory_mib bigint NOT NULL CHECK (memory_mib >= 0),
    released boolean NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (provider_instance_id, identity)
);
