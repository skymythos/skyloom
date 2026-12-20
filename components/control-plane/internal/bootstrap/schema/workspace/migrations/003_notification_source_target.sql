ALTER TABLE workspace_notifications ADD COLUMN IF NOT EXISTS source_key text NULL;
ALTER TABLE workspace_notifications ADD COLUMN IF NOT EXISTS target_kind text NULL;
ALTER TABLE workspace_notifications ADD COLUMN IF NOT EXISTS target_id text NULL;
ALTER TABLE workspace_notifications ADD COLUMN IF NOT EXISTS target_workspace_id text NULL;

DO $$ BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'workspace_notifications_target_shape_check' AND conrelid = 'workspace_notifications'::regclass) THEN
        ALTER TABLE workspace_notifications ADD CONSTRAINT workspace_notifications_target_shape_check CHECK (
            (target_kind IS NULL AND target_id IS NULL AND target_workspace_id IS NULL)
            OR (target_kind IS NOT NULL AND target_kind <> '' AND target_id IS NOT NULL AND target_id <> ''
                AND target_workspace_id IS NOT NULL AND target_workspace_id = workspace_id)
        );
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'workspace_notifications_source_key_nonempty_check' AND conrelid = 'workspace_notifications'::regclass) THEN
        ALTER TABLE workspace_notifications ADD CONSTRAINT workspace_notifications_source_key_nonempty_check
            CHECK (source_key IS NULL OR source_key <> '');
    END IF;
END $$;

CREATE UNIQUE INDEX IF NOT EXISTS workspace_notifications_source_key_uidx
    ON workspace_notifications(user_id, workspace_id, source_key)
    WHERE source_key IS NOT NULL;
