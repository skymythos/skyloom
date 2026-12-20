ALTER TABLE role_agent_sessions
    ADD COLUMN IF NOT EXISTS last_instruction text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS last_invocation_turn_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS execution_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS last_output text NOT NULL DEFAULT '';
