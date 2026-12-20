ALTER TABLE llm_gateways
    ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'llm'
        CHECK (kind IN ('llm', 'embedding'));

DROP INDEX IF EXISTS llm_gateways_singleton_unique;

DO $$ BEGIN
 IF NOT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='llm_gateways' AND column_name='source') THEN
 CREATE UNIQUE INDEX IF NOT EXISTS llm_gateways_kind_singleton_unique ON llm_gateways(kind,singleton);
 END IF;
END $$;
