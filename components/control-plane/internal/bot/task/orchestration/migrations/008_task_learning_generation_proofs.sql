-- 仅学习读取使用回填凭据；Runner 终态原件保留原值。
ALTER TABLE task_employee_learning_refs
    ADD COLUMN IF NOT EXISTS generation_proofs jsonb NOT NULL DEFAULT '{}';

CREATE OR REPLACE VIEW task_resolved_learning_snapshots AS
SELECT s.task_id, s.execution_generation,
       CASE WHEN coalesce(q.generation_proofs, '{}') = '{}' THEN s.snapshot
            ELSE jsonb_set(s.snapshot, '{worknodes}', (
                SELECT jsonb_agg(CASE
                    WHEN coalesce(n->>'generation', '0') = '0'
                     AND proof->>'attempt' = n->>'attempt'
                     AND proof->>'employeeId' = n->'agent'->>'employeeId'
                    THEN jsonb_set(n, '{generation}', proof->'generation')
                    ELSE n END ORDER BY ord)
                FROM jsonb_array_elements(s.snapshot->'worknodes') WITH ORDINALITY AS nodes(n, ord)
                CROSS JOIN LATERAL (SELECT q.generation_proofs->(n->>'id') AS proof) p
            )) END AS snapshot
FROM task_terminal_learning_snapshots s
LEFT JOIN task_employee_learning_refs q USING (task_id, execution_generation);
