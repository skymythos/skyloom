-- P5a：Jira Cloud 部署级 OAuth 2.0 (3LO) app 配置、一次性授权事务与每用户授权。
-- 本迁移幂等：迁移器在每次启动时执行，CREATE TABLE IF NOT EXISTS 保持可重入。

-- 放开 provider CHECK，纳入 jira。内联列约束由 Postgres 自动命名为
-- tracker_connectors_provider_check；DROP IF EXISTS + ADD 使重复迁移安全。
ALTER TABLE tracker_connectors DROP CONSTRAINT IF EXISTS tracker_connectors_provider_check;
ALTER TABLE tracker_connectors ADD CONSTRAINT tracker_connectors_provider_check CHECK (provider IN ('linear', 'jira'));

-- 部署级 Jira OAuth app：client secret 以 AES-256-GCM 加密（AAD 绑定 connector_id），
-- 管理端只读取 secretConfigured；revision 用于管理员并发覆盖保护。
CREATE TABLE IF NOT EXISTS tracker_connector_oauth_configs (
    connector_id text PRIMARY KEY REFERENCES tracker_connectors(id) ON DELETE CASCADE,
    client_id text NOT NULL,
    client_secret_ciphertext text NOT NULL,
    wrapped_dek text NOT NULL,
    key_version text NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_at timestamptz NOT NULL
);

-- 一次性 OAuth 授权事务：state 只存 SHA-256 哈希；PKCE verifier 加密保存；
-- expires_at 是 10 分钟 TTL；完成后由 TakeOAuthTransaction 原子删除。
CREATE TABLE IF NOT EXISTS tracker_oauth_transactions (
    state_hash text PRIMARY KEY,
    connector_id text NOT NULL REFERENCES tracker_connectors(id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    workspace_id text NOT NULL,
    verifier_ciphertext text NOT NULL,
    verifier_wrapped_dek text NOT NULL,
    verifier_key_version text NOT NULL,
    return_to text NOT NULL,
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL
);

CREATE INDEX IF NOT EXISTS tracker_oauth_transactions_expires_at
    ON tracker_oauth_transactions (expires_at);

-- 每用户授权：token 集合 JSON 加密，AAD 绑定 (user_id, connector_id, revision)；
-- cloud_id 来自 accessible-resources，account_id 尽力从 access token 的 JWT sub 解出。
CREATE TABLE IF NOT EXISTS tracker_oauth_grants (
    connector_id text NOT NULL REFERENCES tracker_connectors(id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    workspace_id text NOT NULL,
    ciphertext text NOT NULL,
    wrapped_dek text NOT NULL,
    key_version text NOT NULL,
    cloud_id text NOT NULL,
    account_id text NOT NULL,
    scopes text NOT NULL,
    expires_at timestamptz NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (connector_id, user_id, workspace_id)
);

CREATE INDEX IF NOT EXISTS tracker_oauth_grants_user
    ON tracker_oauth_grants (user_id);
