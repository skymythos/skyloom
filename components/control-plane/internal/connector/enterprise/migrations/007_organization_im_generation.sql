-- 组织企业 IM 的持久接入代次。
--
-- generation 是每个组织一条单调计数器：当“生效的提供方/区域/外部范围”(scope_key)
-- 语义变化时，在同一事务内 +1，永不回退、永不复用，因此 A→B→A 会得到三个不同
-- 代次，旧绑定不会在配置改回时复活。scope_key 只是“是否需要 +1”的判据。
-- 语句全部幂等：服务每次启动都会重放本文件，已有代次不得被回填覆盖。
CREATE TABLE IF NOT EXISTS enterprise_connector.organization_im_generations (
    organization_id uuid PRIMARY KEY,
    generation bigint NOT NULL DEFAULT 0 CHECK (generation >= 0),
    scope_key text NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- 显式停用组织企业 IM 的开关，独立于 active_provider 与 message_enabled
-- （后者只控制共享平台 Bot 长连接）。
ALTER TABLE enterprise_connector.organization_im_policies
    ADD COLUMN IF NOT EXISTS im_disabled boolean NOT NULL DEFAULT false;

-- 存量回填：scope_key 与 Go 侧 effectiveIMScopeKey 保持同一格式。
INSERT INTO enterprise_connector.organization_im_generations(organization_id,generation,scope_key,updated_at)
SELECT p.organization_id,
       CASE WHEN p.active_provider = '' THEN 0 ELSE 1 END,
       CASE
           WHEN p.active_provider = '' THEN ''
           WHEN c.id IS NULL THEN 'missing:' || p.active_provider
           ELSE c.id || '|' || c.region || '|' || btrim(c.external_tenant_id)
       END,
       now()
FROM enterprise_connector.organization_im_policies p
LEFT JOIN enterprise_connector.provider_configs c
       ON c.organization_id = p.organization_id AND c.id = p.active_provider
ON CONFLICT (organization_id) DO NOTHING;
