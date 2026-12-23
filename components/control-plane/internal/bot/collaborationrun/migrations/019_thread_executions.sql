BEGIN;
SELECT pg_advisory_xact_lock(hashtext('fusion:collaborationrun:migrate'));
ALTER TABLE collaboration_roots ADD COLUMN IF NOT EXISTS thread_execution_count integer NOT NULL DEFAULT 0 CHECK (thread_execution_count >= 0);
DO $$
DECLARE c record;
BEGIN
  FOR c IN SELECT conname FROM pg_constraint
    WHERE conrelid='collaboration_roots'::regclass AND contype='c'
      AND pg_get_constraintdef(oid) LIKE '%active_count <= admitted_count%'
  LOOP
    EXECUTE format('ALTER TABLE collaboration_roots DROP CONSTRAINT %I',c.conname);
  END LOOP;
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid='collaboration_roots'::regclass AND conname='collaboration_roots_execution_slots') THEN
    ALTER TABLE collaboration_roots ADD CONSTRAINT collaboration_roots_execution_slots CHECK (active_count <= admitted_count + thread_execution_count);
  END IF;
END $$;
CREATE TABLE IF NOT EXISTS collaboration_thread_executions (
    id text PRIMARY KEY,
    root_id text NOT NULL REFERENCES collaboration_roots(id),
    owner_user_id text NOT NULL,
    workspace_id text NOT NULL,
    parent_conversation_id text NOT NULL,
    source_turn_id text NOT NULL,
    conversation_id text NOT NULL,
    turn_id text NOT NULL,
    target jsonb NOT NULL,
    start_key text NOT NULL,
    request_digest text NOT NULL,
    state text NOT NULL CHECK (state IN ('dispatch_intent','accepted','unknown','cancel_requested','terminal')),
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    terminal_status text NOT NULL DEFAULT '',
    raw_usage jsonb NOT NULL DEFAULT '[]',
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE(owner_user_id,workspace_id,start_key),
    UNIQUE(owner_user_id,workspace_id,conversation_id,turn_id)
);
CREATE INDEX IF NOT EXISTS collaboration_thread_executions_pending ON collaboration_thread_executions(id) WHERE state <> 'terminal';
CREATE INDEX IF NOT EXISTS collaboration_thread_executions_root ON collaboration_thread_executions(root_id);
COMMIT;
