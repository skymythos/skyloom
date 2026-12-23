-- Cowork 流程 whitelist of one assistant (P2). The column holds a JSON array of
-- definition ids; membership in the Workspace and the published revision are
-- validated by the service, which needs the Cowork revision table.
-- Replay-safe: Migrate runs on every boot.
ALTER TABLE agent_coworks
    ADD COLUMN IF NOT EXISTS flows jsonb NOT NULL DEFAULT '[]'::jsonb;

DO $$ BEGIN
    ALTER TABLE agent_coworks
        ADD CONSTRAINT agent_coworks_flows_check
        CHECK (jsonb_typeof(flows) = 'array' AND jsonb_array_length(flows) <= 32);
EXCEPTION
    WHEN duplicate_object THEN NULL;
END $$;
