ALTER TABLE sandbox_resource_reservations ADD COLUMN IF NOT EXISTS revision BIGINT NOT NULL DEFAULT 1;
