-- 只替换旧的状态枚举和终态时间约束，保留计数、预算及取消约束。
DO $$ DECLARE c record; BEGIN
 FOR c IN SELECT conname FROM pg_constraint WHERE conrelid='collaboration_roots'::regclass AND contype='c'
 AND (conname='collaboration_roots_state_check' OR pg_get_constraintdef(oid) LIKE '%terminal_at IS NULL%')
 LOOP EXECUTE format('ALTER TABLE collaboration_roots DROP CONSTRAINT %I',c.conname); END LOOP;
END $$;
ALTER TABLE collaboration_roots ADD CONSTRAINT collaboration_roots_state_check CHECK (state IN ('active','paused','cancelling','completed','failed','cancelled','expired'));
ALTER TABLE collaboration_roots ADD CONSTRAINT collaboration_roots_terminal_time_check CHECK ((state IN ('active','paused','cancelling'))=(terminal_at IS NULL));
DROP INDEX collaboration_roots_one_active;
CREATE UNIQUE INDEX collaboration_roots_one_active ON collaboration_roots(organization_id,conversation_id) WHERE state IN ('active','paused','cancelling');
DROP INDEX collaboration_roots_deadline;
CREATE INDEX collaboration_roots_deadline ON collaboration_roots(deadline_at) WHERE state IN ('active','paused');
DROP INDEX collaboration_roots_authority;
CREATE INDEX collaboration_roots_authority ON collaboration_roots(authority_checked_at) WHERE state IN ('active','paused');
