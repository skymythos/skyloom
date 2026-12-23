CREATE INDEX IF NOT EXISTS sandbox_diagnostic_receipts_origin_lookup
    ON sandbox_diagnostic_receipts(user_id,workspace_id,conversation_id,turn_id,delegation_id,execution_id,id)
    WHERE phase='terminal' AND ready;
