ALTER TABLE llm_gateways ADD COLUMN IF NOT EXISTS source_gateway_id text NOT NULL DEFAULT '';
