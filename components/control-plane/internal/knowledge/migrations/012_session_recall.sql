ALTER TABLE knowledge_control.recall_evidence
    ADD COLUMN IF NOT EXISTS conversation_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS turn_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS execution_kind text NOT NULL DEFAULT '';
