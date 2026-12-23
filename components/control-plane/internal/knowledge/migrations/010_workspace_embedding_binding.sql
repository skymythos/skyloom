ALTER TABLE knowledge_control.knowledge_bases ADD COLUMN IF NOT EXISTS embedding_binding jsonb NOT NULL DEFAULT 'null'::jsonb;
