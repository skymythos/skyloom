CREATE TABLE IF NOT EXISTS knowledge_control.platform_models (
    id uuid PRIMARY KEY,
    gateway_id text NOT NULL,
    gateway_model text NOT NULL,
    display_name text NOT NULL,
    type text NOT NULL CHECK (type IN ('chat','embedding','rerank','vllm')),
    description text NOT NULL DEFAULT '',
    is_default boolean NOT NULL DEFAULT false,
    parameters jsonb NOT NULL DEFAULT '{}'::jsonb,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_by text NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS platform_models_gateway_type_model_unique
    ON knowledge_control.platform_models(gateway_id, type, gateway_model);
CREATE UNIQUE INDEX IF NOT EXISTS platform_models_default_type_unique
    ON knowledge_control.platform_models(type) WHERE is_default;
