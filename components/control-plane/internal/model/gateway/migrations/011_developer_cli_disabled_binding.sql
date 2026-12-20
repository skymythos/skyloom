-- 无模型的显式禁用使用 NULL gateway_id，仍保留所有已绑定记录与原有外键。
ALTER TABLE platform_developer_agent_cli_profiles
    ALTER COLUMN gateway_id DROP NOT NULL;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'platform_developer_agent_cli_profiles'::regclass
          AND conname = 'developer_agent_cli_profile_binding_check'
    ) THEN
        ALTER TABLE platform_developer_agent_cli_profiles
            ADD CONSTRAINT developer_agent_cli_profile_binding_check CHECK (
                (gateway_id IS NULL AND model = '' AND NOT enabled)
                OR (gateway_id IS NOT NULL AND gateway_id <> '' AND model <> '')
            );
    END IF;
END $$;
