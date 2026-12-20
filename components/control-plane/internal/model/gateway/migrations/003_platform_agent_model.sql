CREATE TABLE IF NOT EXISTS platform_agent_model_selection (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    gateway_id text NOT NULL REFERENCES llm_gateways(id) ON DELETE RESTRICT,
    model text NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_by uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    updated_at timestamptz NOT NULL
);
