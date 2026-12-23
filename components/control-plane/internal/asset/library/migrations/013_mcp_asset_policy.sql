-- 全量 Marketplace MCP 资产统一工具执行策略（独立于不可变发布，支持资产启用开关、默认执行策略与单工具 allow/ask/deny）。
CREATE TABLE IF NOT EXISTS marketplace_mcp_asset_policies (
    asset_id uuid PRIMARY KEY,
    enabled boolean NOT NULL DEFAULT TRUE,
    default_policy text NOT NULL DEFAULT '' CHECK (default_policy IN ('', 'allow', 'ask', 'deny')),
    tool_policies jsonb NOT NULL DEFAULT '{}'::jsonb,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_by text NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS marketplace_mcp_asset_policy_audit (
    asset_id uuid NOT NULL,
    revision bigint NOT NULL,
    enabled boolean NOT NULL,
    default_policy text NOT NULL,
    tool_policies jsonb NOT NULL,
    updated_by text NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (asset_id, revision)
);
