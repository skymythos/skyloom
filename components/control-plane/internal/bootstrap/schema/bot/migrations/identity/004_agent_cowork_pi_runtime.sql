-- runtimeId "pi" (SoL-Pi) joins codex and claude for Agent Cowork assistants.
-- The API enum and the shared runner catalog already accept it; without this
-- the CHECK constraint turns a valid save into a constraint violation.
-- Replay-safe: Migrate runs on every boot.
DO $$ BEGIN
    ALTER TABLE agent_coworks DROP CONSTRAINT IF EXISTS agent_coworks_runtime_check;
    ALTER TABLE agent_coworks
        ADD CONSTRAINT agent_coworks_runtime_check
        CHECK (runtime_id IN ('', 'codex', 'claude', 'pi'));
END $$;
