ALTER TABLE knowledge_control.knowledge_bases
    ADD COLUMN IF NOT EXISTS updated_by text NOT NULL DEFAULT '';
