-- Runtime selection and per-Turn instructions for the Agent Cowork session
-- runtime (P1). Replay-safe: Migrate runs on every boot.
ALTER TABLE agent_coworks
    ADD COLUMN IF NOT EXISTS runtime_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS instructions text NOT NULL DEFAULT '';

DO $$ BEGIN
    ALTER TABLE agent_coworks
        ADD CONSTRAINT agent_coworks_runtime_check
        CHECK (runtime_id IN ('', 'codex', 'claude'));
EXCEPTION
    WHEN duplicate_object THEN NULL;
END $$;

DO $$ BEGIN
    ALTER TABLE agent_coworks
        ADD CONSTRAINT agent_coworks_instructions_check
        CHECK (char_length(instructions) <= 4000);
EXCEPTION
    WHEN duplicate_object THEN NULL;
END $$;
