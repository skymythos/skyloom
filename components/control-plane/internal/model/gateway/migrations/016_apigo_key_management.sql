ALTER TABLE llm_gateway_key_deliveries
    ADD COLUMN IF NOT EXISTS remote_member_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS replacing boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS suspending boolean NOT NULL DEFAULT false;
