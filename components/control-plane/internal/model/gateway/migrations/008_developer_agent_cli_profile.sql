CREATE TABLE IF NOT EXISTS platform_developer_agent_cli_profiles (
    cli_id text PRIMARY KEY,
    enabled boolean NOT NULL,
    gateway_id text NOT NULL REFERENCES llm_gateways(id) ON DELETE RESTRICT,
    model text NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_by text NOT NULL,
    updated_at timestamptz NOT NULL
);
