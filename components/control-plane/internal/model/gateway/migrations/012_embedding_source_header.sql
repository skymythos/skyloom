ALTER TABLE llm_gateways ADD COLUMN IF NOT EXISTS source text NOT NULL DEFAULT 'custom' CHECK (source IN ('builtin','custom'));
DROP INDEX IF EXISTS llm_gateways_kind_singleton_unique;
DO $$ BEGIN
 IF NOT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='llm_gateways' AND column_name='enabled') THEN
 CREATE UNIQUE INDEX IF NOT EXISTS llm_gateways_source_singleton_unique ON llm_gateways(kind,source,singleton);
 END IF;
END $$;
ALTER TABLE platform_llm_credential_revisions ADD COLUMN IF NOT EXISTS auth_mode text NOT NULL DEFAULT 'bearer' CHECK (auth_mode IN ('bearer','header'));
ALTER TABLE platform_llm_credential_revisions ADD COLUMN IF NOT EXISTS header_key text NOT NULL DEFAULT '';
