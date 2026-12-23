CREATE INDEX IF NOT EXISTS task_orchestration_records_active_observation_idx
    ON task_orchestration_records (task_id) INCLUDE (workspace_id, revision)
    WHERE status = 'active'
      AND payload->>'terminalAt' IS NULL
      AND payload->'creation'->>'status' = 'succeeded'
      AND COALESCE(payload->'creation'->>'runId', '') <> ''
      AND COALESCE(payload->'request'->>'modelSource', '') NOT IN ('subscription', 'local_cli')
      AND COALESCE(payload->'sandbox'->>'id', '') <> ''
      AND payload->'sandbox'->>'taskId' = sandbox_id;
