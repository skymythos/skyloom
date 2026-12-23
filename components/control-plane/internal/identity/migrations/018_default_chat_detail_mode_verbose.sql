-- 将对话信息模式默认改为 verbose，并将历史默认 default 存量行一次性迁移为 verbose。
-- Migrate 在每次进程启动时重放；通过列存在性门禁确保只迁移一次，不覆盖升级后用户主动切回 default 的选择。
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_attribute
        WHERE attrelid = 'account_profiles'::regclass
          AND attname = 'chat_detail_mode_verbose_migrated'
          AND NOT attisdropped
    ) THEN
        ALTER TABLE account_profiles
            ADD COLUMN chat_detail_mode_verbose_migrated boolean NOT NULL DEFAULT true,
            ALTER COLUMN chat_detail_mode SET DEFAULT 'verbose';
        UPDATE account_profiles
            SET chat_detail_mode = 'verbose', revision = revision + 1, updated_at = now()
            WHERE chat_detail_mode = 'default';
    END IF;
END $$;
