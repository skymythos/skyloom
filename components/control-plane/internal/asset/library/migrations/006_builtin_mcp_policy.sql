-- 内置目录由代码拥有，企业策略独立保存；未配置项默认关闭，无历史授权回填。
CREATE TABLE IF NOT EXISTS marketplace_builtin_mcp_policies (
 asset_id uuid PRIMARY KEY,
 enabled boolean NOT NULL,
 allowed_tools jsonb NOT NULL,
 revision bigint NOT NULL CHECK(revision > 0),
 updated_by text NOT NULL,
 updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS marketplace_builtin_mcp_policy_audit (
 asset_id uuid NOT NULL,
 revision bigint NOT NULL,
 enabled boolean NOT NULL,
 allowed_tools jsonb NOT NULL,
 updated_by text NOT NULL,
 updated_at timestamptz NOT NULL,
 PRIMARY KEY(asset_id,revision)
);
