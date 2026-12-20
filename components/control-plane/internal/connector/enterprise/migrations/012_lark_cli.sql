-- CLI 默认关闭，旧只读配置不自动升级为完整用户委托能力；原授权与密文保留。
ALTER TABLE enterprise_connector.provider_configs
  ADD COLUMN IF NOT EXISTS lark_cli_enabled boolean NOT NULL DEFAULT false,
  ADD COLUMN IF NOT EXISTS lark_cli_scopes text[] NOT NULL DEFAULT '{}';
