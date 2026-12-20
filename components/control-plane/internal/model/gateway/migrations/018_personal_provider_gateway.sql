-- 个人官方网关行由服务端目录按需创建，旧行和凭据引用保持原样。
ALTER TABLE llm_gateways DROP CONSTRAINT IF EXISTS llm_gateways_kind_check;
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'llm_gateways'::regclass AND conname = 'llm_gateways_supported_kind'
    ) THEN
        ALTER TABLE llm_gateways ADD CONSTRAINT llm_gateways_supported_kind
            CHECK (kind IN ('llm', 'embedding', 'personal-provider'));
    END IF;
END $$;
