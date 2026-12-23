DO $$
DECLARE
    pk_name text;
BEGIN
    SELECT tc.constraint_name INTO pk_name
    FROM information_schema.table_constraints tc
    JOIN information_schema.key_column_usage kcu
      ON tc.constraint_name = kcu.constraint_name
     AND tc.table_schema = kcu.table_schema
    WHERE tc.table_schema = current_schema()
      AND tc.table_name = 'managed_run_invocations'
      AND tc.constraint_type = 'PRIMARY KEY'
    GROUP BY tc.constraint_name
    HAVING array_agg(kcu.column_name::text ORDER BY kcu.ordinal_position) <> ARRAY['idempotency_key'];

    IF pk_name IS NOT NULL THEN
        EXECUTE format('ALTER TABLE managed_run_invocations DROP CONSTRAINT %I', pk_name);
        ALTER TABLE managed_run_invocations ADD PRIMARY KEY (idempotency_key);
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS managed_run_invocations_parent_idx
    ON managed_run_invocations (workspace_id, parent_run_id, node_id, attempt, created_at);

DROP INDEX IF EXISTS managed_runs_claim_idx;

CREATE INDEX IF NOT EXISTS managed_runs_queued_claim_idx
    ON managed_runs (created_at)
    WHERE state = 'queued';

CREATE INDEX IF NOT EXISTS managed_runs_running_lease_idx
    ON managed_runs (lease_until, created_at)
    WHERE state = 'running';
