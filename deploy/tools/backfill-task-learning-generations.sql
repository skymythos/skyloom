-- psql -X -v workspace_id=... -v owner_id=... [-v apply=on] -f backfill-task-learning-generations.sql
-- 默认预览；串行化冲突时整次重试。凭据只进入员工学习队列，原始执行快照保留。
\set ON_ERROR_STOP on
\if :{?apply}
\else
\set apply off
\endif
BEGIN ISOLATION LEVEL REPEATABLE READ;

CREATE TEMP TABLE generation_audit ON COMMIT DROP AS
WITH nodes AS (
    SELECT s.task_id, s.execution_generation AS epoch, s.snapshot, r.payload->'request' AS request,
           r.payload->'listSnapshot' AS recorded, q.state, q.generation_proofs, n, o.run_id,
           (SELECT count(*) FROM jsonb_array_elements(s.snapshot->'worknodes') item WHERE item->>'id'=n->>'id') AS node_count
    FROM task_terminal_learning_snapshots s
    JOIN task_orchestration_records r USING (task_id)
    LEFT JOIN task_employee_learning_refs q ON (q.task_id,q.execution_generation)=(s.task_id,s.execution_generation)
         AND q.workspace_id=r.workspace_id AND q.user_id=s.snapshot->>'createdByUserId'
    LEFT JOIN observability_runs o ON o.task_id=s.task_id AND o.workspace_id=r.workspace_id
         AND o.payload->>'taskId'=s.task_id AND o.payload->>'workspaceId'=r.workspace_id
         AND o.payload->>'flowId'=s.snapshot->>'flowId' AND o.payload->>'ownerUserId'=s.snapshot->>'createdByUserId'
         AND coalesce(o.payload->>'projectId','')=coalesce(s.snapshot->>'projectId','')
         AND o.payload->>'workloadKind'='workflow' AND o.payload->>'status'=s.snapshot->>'status'
         AND o.payload->>'endedAt' IS NOT NULL
    CROSS JOIN LATERAL jsonb_array_elements(s.snapshot->'worknodes') n
    WHERE r.workspace_id=:'workspace_id' AND r.payload->'request'->>'createdByUserId'=:'owner_id'
      AND coalesce(n->>'generation','0')='0'
), matched AS (
    SELECT nodes.*, (
        SELECT CASE WHEN count(*)=1 AND bool_and(other-'generation'=n-'generation')
                    THEN min(coalesce((other->>'generation')::int,0)) END
        FROM jsonb_array_elements(recorded->'worknodes') other
        WHERE other->>'id'=n->>'id'
    ) AS recorded_generation
    FROM nodes
), decisions AS (
    SELECT *, CASE
      WHEN node_count<>1 OR coalesce(n->>'id','')='' THEN 'ambiguous_worknode'
      WHEN state IS NULL THEN 'missing_learning_ref'
      WHEN run_id IS NULL THEN 'missing_matching_run'
      WHEN NOT coalesce(snapshot->>'taskId'=task_id AND request->>'taskId'=task_id
        AND snapshot->>'createdByUserId'=:'owner_id' AND snapshot->>'workspaceId'=:'workspace_id'
        AND request->>'workspaceId'=:'workspace_id'
        AND coalesce(request->>'projectId','')=coalesce(snapshot->>'projectId','')
        AND (snapshot->>'executionGeneration')::int=epoch
        AND recorded->>'taskId'=task_id AND recorded->>'workspaceId'=:'workspace_id'
        AND recorded->>'createdByUserId'=:'owner_id'
        AND coalesce(recorded->>'projectId','')=coalesce(snapshot->>'projectId','')
        AND (recorded->>'executionGeneration')::int=epoch AND recorded->>'status'=snapshot->>'status'
        AND snapshot->>'runtimeAvailable'='true' AND snapshot->'creation'->>'status'='succeeded',false)
        THEN 'identity_or_epoch_mismatch'
      WHEN coalesce(n->'agent'->>'employeeId','')='' OR
        (SELECT count(*) FROM jsonb_array_elements(request->'frozenFlow'->'worknodes') f
         WHERE f->>'id'=n->>'id')<>1 OR NOT EXISTS (
        SELECT 1 FROM jsonb_array_elements(request->'frozenFlow'->'worknodes') f
        WHERE f->>'id'=n->>'id' AND f->>'employeeId'=n->'agent'->>'employeeId') THEN 'unconfirmed_employee'
      WHEN coalesce((n->>'attempt')::int,0)<1 OR NOT coalesce(
           (n->>'status'='completed' AND length(trim(n->>'result'))>0)
        OR (n->>'status'='failed' AND length(trim(n->>'failure'))>0),false) THEN 'missing_terminal_result'
      WHEN recorded_generation IS NULL THEN 'missing_matching_attempt'
      WHEN EXISTS (SELECT 1 FROM jsonb_array_elements(n->'attempts') h
        WHERE (h->>'generation')::int>epoch OR ((h->>'attempt')::int=(n->>'attempt')::int
          AND (h->>'generation')::int>0 AND ((h->>'generation')::int<>coalesce(nullif(recorded_generation,0),epoch)
            OR h->>'status' IS DISTINCT FROM n->>'status' OR h->>'result' IS DISTINCT FROM n->>'result'
            OR h->>'failure' IS DISTINCT FROM n->>'failure')))
        THEN 'conflicting_attempt_history'
      WHEN recorded_generation BETWEEN 1 AND epoch THEN 'recorded_worknode_generation'
      -- Runner 首轮节点从 1 开始，任何跨代执行必使 Task 代次递增；
      -- 仅匹配真实终态、归属、同一节点尝试和结果后才能使用这一不变量。
      WHEN recorded_generation=0 AND epoch=1 THEN 'corroborated_first_execution'
      ELSE 'ambiguous_generation' END AS reason
    FROM matched
)
SELECT task_id, epoch, n->>'id' AS node, (n->>'attempt')::int AS attempt,
       n->'agent'->>'employeeId' AS employee, n->'agent'->'runtime'->>'id' AS runtime,
       run_id, reason, state, generation_proofs ? (n->>'id') AS already_recorded,
       CASE reason WHEN 'recorded_worknode_generation' THEN recorded_generation
                   WHEN 'corroborated_first_execution' THEN 1 END AS generation
FROM decisions;

SELECT * FROM generation_audit ORDER BY task_id,node;

-- 单列未留存明细的早期尝试，不能把当前终态或原因移植到它们。
SELECT a.task_id,a.epoch,a.node, prior AS missing_attempt
FROM generation_audit a JOIN task_terminal_learning_snapshots s
  ON (s.task_id,s.execution_generation)=(a.task_id,a.epoch)
CROSS JOIN LATERAL generate_series(1,a.attempt-1) prior
WHERE NOT EXISTS (SELECT 1 FROM jsonb_array_elements(s.snapshot->'worknodes') n,
                  LATERAL jsonb_array_elements(n->'attempts') h
                  WHERE n->>'id'=a.node AND (h->>'attempt')::int=prior AND (h->>'generation')::int>0)
ORDER BY a.task_id,prior;

SELECT r.task_id, j.state AS creation_state, j.step, j.failure_code, 'no_terminal_snapshot' AS reason
FROM task_orchestration_records r LEFT JOIN task_creation_jobs j USING (task_id)
WHERE r.workspace_id=:'workspace_id' AND r.payload->'request'->>'createdByUserId'=:'owner_id'
 AND NOT EXISTS (SELECT 1 FROM task_terminal_learning_snapshots s WHERE s.task_id=r.task_id)
ORDER BY r.task_id;

\if :apply
WITH recoverable AS (
    SELECT task_id,epoch,jsonb_object_agg(node,jsonb_build_object('attempt',attempt,'generation',generation,
        'employeeId',employee,'runId',run_id,'basis',reason)) AS proofs
    FROM generation_audit WHERE generation IS NOT NULL AND NOT already_recorded GROUP BY task_id,epoch
)
UPDATE task_employee_learning_refs q
SET generation_proofs=q.generation_proofs||r.proofs,
    state=CASE WHEN q.state='succeeded' THEN 'pending' ELSE q.state END,
    available_at=CASE WHEN q.state='succeeded' THEN clock_timestamp() ELSE q.available_at END,
    updated_at=clock_timestamp()
FROM recoverable r WHERE (q.task_id,q.execution_generation)=(r.task_id,r.epoch)
  AND q.workspace_id=:'workspace_id' AND q.user_id=:'owner_id' AND q.state<>'leased'
RETURNING q.task_id,q.execution_generation,q.state;
\endif
COMMIT;
