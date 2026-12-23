-- P5 治理: per-assistant quota and the assistant DM switch. The quota column
-- holds a JSON object ({"turnsPerDay":…,"tokensPerDay":…,"maxConcurrentSessions":…});
-- 0 or an absent key means unlimited. Limits are enforced by the governance
-- service, not by the row, but the caps below keep an operator typo out of the
-- table. Replay-safe: Migrate runs on every boot.
ALTER TABLE agent_coworks
    ADD COLUMN IF NOT EXISTS dm_enabled boolean NOT NULL DEFAULT false;
ALTER TABLE agent_coworks
    ADD COLUMN IF NOT EXISTS quota jsonb NOT NULL DEFAULT '{}'::jsonb;

DO $$ BEGIN
    ALTER TABLE agent_coworks
        ADD CONSTRAINT agent_coworks_quota_check
        CHECK (
            jsonb_typeof(quota) = 'object'
            AND COALESCE((quota->>'turnsPerDay')::bigint, 0) BETWEEN 0 AND 100000
            AND COALESCE((quota->>'tokensPerDay')::bigint, 0) BETWEEN 0 AND 10000000000
            AND COALESCE((quota->>'maxConcurrentSessions')::bigint, 0) BETWEEN 0 AND 32
        );
EXCEPTION
    WHEN duplicate_object THEN NULL;
END $$;
