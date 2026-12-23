-- 将未自定义重命名的组织默认工作区从历史名称 Public 迁移为 Default。
-- Migrate 在每次进程启动时重放；通过列存在性门禁确保只迁移一次，不覆盖升级后管理员主动改回 Public 的选择。
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_attribute
        WHERE attrelid = 'workspaces'::regclass
          AND attname = 'default_name_migrated'
          AND NOT attisdropped
    ) THEN
        ALTER TABLE workspaces
            ADD COLUMN default_name_migrated boolean NOT NULL DEFAULT true;
        UPDATE workspaces
            SET name = 'Default', revision = revision + 1, updated_at = now()
            WHERE is_public AND name = 'Public';
    END IF;
END $$;
