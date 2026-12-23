-- Only identifiers enter the employee-learning queue. Task bodies and Runner
-- artifacts remain in their existing authority and are reread on consumption.
CREATE TABLE IF NOT EXISTS task_terminal_learning_snapshots (
    task_id text NOT NULL REFERENCES task_orchestration_records(task_id) ON DELETE CASCADE,
    execution_generation integer NOT NULL CHECK (execution_generation > 0),
    snapshot jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(task_id,execution_generation)
);
CREATE TABLE IF NOT EXISTS task_employee_learning_refs (
    task_id text NOT NULL REFERENCES task_orchestration_records(task_id) ON DELETE CASCADE,
    execution_generation integer NOT NULL CHECK (execution_generation > 0),
    workspace_id text NOT NULL,
    user_id text NOT NULL,
    state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending','leased','succeeded')),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    available_at timestamptz NOT NULL DEFAULT now(),
    lease_token text,
    lease_until timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(task_id,execution_generation),
    CONSTRAINT task_employee_learning_refs_lease_shape CHECK (
        (state='leased' AND lease_token IS NOT NULL AND lease_until IS NOT NULL)
        OR (state<>'leased' AND lease_token IS NULL AND lease_until IS NULL)
    )
);
CREATE INDEX IF NOT EXISTS task_employee_learning_refs_claim_idx
    ON task_employee_learning_refs(state,available_at,lease_until,task_id);

INSERT INTO task_terminal_learning_snapshots(task_id,execution_generation,snapshot)
SELECT task_id,active_execution_generation,payload->'finalSnapshot'
FROM task_orchestration_records
WHERE payload->>'terminalAt' IS NOT NULL AND payload->'finalSnapshot' IS NOT NULL
ON CONFLICT (task_id,execution_generation) DO NOTHING;

INSERT INTO task_employee_learning_refs(task_id,execution_generation,workspace_id,user_id)
SELECT r.task_id,r.active_execution_generation,r.workspace_id,r.payload #>> '{request,createdByUserId}'
FROM task_orchestration_records r
JOIN task_terminal_learning_snapshots s ON s.task_id=r.task_id AND s.execution_generation=r.active_execution_generation
WHERE r.payload->>'terminalAt' IS NOT NULL
  AND COALESCE(r.payload #>> '{request,createdByUserId}','')<>''
ON CONFLICT (task_id,execution_generation) DO NOTHING;
