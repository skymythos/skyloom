ALTER TABLE knowledge_control.documents
    ADD COLUMN IF NOT EXISTS source_kind text NOT NULL DEFAULT 'unknown'
    CHECK (source_kind IN ('unknown', 'manual', 'upload', 'lark', 'slack'));
