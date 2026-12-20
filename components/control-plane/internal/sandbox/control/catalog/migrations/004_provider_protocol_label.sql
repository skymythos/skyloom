-- 旧目录曾将当前 Provider V1 标为 fusion.sandbox/v1；协议校验已统一为 fusion.provider/v1。
-- 只升级目录中精确的单项旧标识，递增 revision 使旧页面得到 CAS 冲突。
-- 不改写冻结执行、Template、能力、资源预算、连接凭证或未知/混合协议声明。
BEGIN;

UPDATE sandbox_provider_definitions
SET protocol_versions = '["fusion.provider/v1"]'::jsonb,
    revision = revision + 1,
    updated_by = 'migration:provider-protocol-v1',
    updated_at = CURRENT_TIMESTAMP
WHERE protocol_versions = '["fusion.sandbox/v1"]'::jsonb;

UPDATE sandbox_provider_instances
SET protocol_versions = '["fusion.provider/v1"]'::jsonb,
    revision = revision + 1,
    updated_by = 'migration:provider-protocol-v1',
    updated_at = CURRENT_TIMESTAMP
WHERE protocol_versions = '["fusion.sandbox/v1"]'::jsonb;

COMMIT;
