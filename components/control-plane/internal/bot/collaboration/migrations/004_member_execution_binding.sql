ALTER TABLE role_agent_sessions ADD COLUMN IF NOT EXISTS execution_binding jsonb;
-- A Hub release is an identity; each recommendation creates a distinct member.
DROP INDEX IF EXISTS role_agent_sessions_active_release_idx;
