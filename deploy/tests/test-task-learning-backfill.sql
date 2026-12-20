-- 用 psql -X -f 执行；所有夹具和视图只在当前连接的临时 schema 内存在。
\set ON_ERROR_STOP on
SET search_path=pg_temp;
CREATE TEMP TABLE task_terminal_learning_snapshots(task_id text,execution_generation int,snapshot jsonb);
CREATE TEMP TABLE task_employee_learning_refs(task_id text,execution_generation int,workspace_id text,
    user_id text,state text,available_at timestamptz,updated_at timestamptz);
CREATE TEMP TABLE task_orchestration_records(task_id text,workspace_id text,payload jsonb);
CREATE TEMP TABLE observability_runs(run_id text,task_id text,workspace_id text,payload jsonb);
CREATE TEMP TABLE task_creation_jobs(task_id text,state text,step text,failure_code text);
\ir ../../components/control-plane/internal/bot/task/orchestration/migrations/008_task_learning_generation_proofs.sql

INSERT INTO task_terminal_learning_snapshots
SELECT id,epoch,jsonb_build_object('taskId',id,'executionGeneration',epoch,'createdByUserId','owner','workspaceId','ws',
    'projectId','project','flowId','flow','runtimeAvailable',true,'status','completed','creation','{"status":"succeeded"}'::jsonb,
    'worknodes',jsonb_build_array('{"id":"work","status":"completed","attempt":1,"result":"checked","agent":{"employeeId":"employee"}}'::jsonb))
FROM (VALUES ('first',1),('direct',3),('rerun',3),('leased',1),('blocked',1),('foreign',1),('missing_run',1),
    ('other_employee',1),('changed_result',1),('missing_outcome',1),('contradiction',1),('ambiguous_record',1),('changed_history',1)) f(id,epoch);
UPDATE task_terminal_learning_snapshots SET snapshot=jsonb_set(snapshot,'{worknodes,0,attempts}',
    '[{"attempt":1,"generation":2,"status":"completed"}]') WHERE task_id='contradiction';
UPDATE task_terminal_learning_snapshots SET snapshot=snapshot #- '{worknodes,0,result}' WHERE task_id='missing_outcome';
UPDATE task_terminal_learning_snapshots SET snapshot=jsonb_set(snapshot,'{worknodes,0,attempts}',
    '[{"attempt":1,"generation":1,"status":"failed","failure":"different outcome"}]') WHERE task_id='changed_history';
INSERT INTO task_orchestration_records
SELECT task_id,'ws',jsonb_build_object('request',jsonb_build_object('taskId',task_id,'workspaceId','ws','projectId','project',
    'createdByUserId',CASE WHEN task_id='foreign' THEN 'bob' ELSE 'owner' END,
    'frozenFlow',jsonb_build_object('worknodes',jsonb_build_array(jsonb_build_object('id','work','employeeId',
        CASE WHEN task_id='other_employee' THEN 'other' ELSE 'employee' END)))),
    'listSnapshot',CASE task_id WHEN 'direct' THEN jsonb_set(snapshot,'{worknodes,0,generation}','2')
        WHEN 'changed_result' THEN jsonb_set(snapshot,'{worknodes,0,result}','"other"') ELSE snapshot END)
FROM task_terminal_learning_snapshots;
UPDATE task_orchestration_records SET payload=jsonb_set(payload,'{listSnapshot,worknodes}',
    (payload#>'{listSnapshot,worknodes}')||'{"id":"work","attempt":2,"generation":2}') WHERE task_id='ambiguous_record';
INSERT INTO task_employee_learning_refs
SELECT task_id,execution_generation,'ws','owner',CASE task_id WHEN 'leased' THEN 'leased'
        WHEN 'blocked' THEN 'credentials_required' ELSE 'succeeded' END,now(),now()
FROM task_terminal_learning_snapshots;
INSERT INTO observability_runs
SELECT 'run-'||task_id,task_id,'ws',snapshot||'{"ownerUserId":"owner","workloadKind":"workflow","endedAt":"2026-01-01"}'
FROM task_terminal_learning_snapshots WHERE task_id<>'missing_run';
\set workspace_id ws
\set owner_id owner
\ir ../tools/backfill-task-learning-generations.sql
DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM task_employee_learning_refs WHERE generation_proofs<>'{}') THEN RAISE EXCEPTION 'preview wrote data'; END IF;
END $$;
\set apply on
\ir ../tools/backfill-task-learning-generations.sql
CREATE TEMP TABLE first_repair AS TABLE task_employee_learning_refs;
\ir ../tools/backfill-task-learning-generations.sql
DO $$ BEGIN
 IF (SELECT array_agg(task_id ORDER BY task_id) FROM task_employee_learning_refs WHERE generation_proofs<>'{}')
     IS DISTINCT FROM ARRAY['blocked','direct','first'] THEN RAISE EXCEPTION 'unconfirmed source or missing proof'; END IF;
 IF (SELECT array_agg(task_id ORDER BY task_id) FROM task_employee_learning_refs WHERE state='pending')
     IS DISTINCT FROM ARRAY['direct','first'] THEN RAISE EXCEPTION 'incorrect queue state'; END IF;
 IF EXISTS(SELECT * FROM task_employee_learning_refs EXCEPT SELECT * FROM first_repair) THEN RAISE EXCEPTION 'replay changed rows'; END IF;
 IF EXISTS(SELECT 1 FROM task_terminal_learning_snapshots WHERE snapshot->'worknodes'->0 ? 'generation') THEN RAISE EXCEPTION 'mutated archive'; END IF;
 IF (SELECT snapshot#>>'{worknodes,0,generation}' FROM task_resolved_learning_snapshots WHERE task_id='direct') IS DISTINCT FROM '2'
 OR (SELECT snapshot#>>'{worknodes,0,generation}' FROM task_resolved_learning_snapshots WHERE task_id='first') IS DISTINCT FROM '1'
 THEN RAISE EXCEPTION 'incorrect effective generation'; END IF;
END $$;
