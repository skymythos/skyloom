SELECT t.task_id, t.workspace_id, t.sandbox_id, t.revision, t.status, t.runtime_generation, t.active_execution_generation,
       jsonb_strip_nulls(jsonb_build_object(
           'taskId', record."taskId", 'workspaceId', record."workspaceId", 'sandboxId', record."sandboxId",
           'runtimeGeneration', record."runtimeGeneration", 'activeExecutionGeneration', record."activeExecutionGeneration",
           'localFrozen', record."localFrozen", 'lost', record.lost, 'deletionPending', record."deletionPending",
           'sandboxDeleted', record."sandboxDeleted", 'personalDeadline', record."personalDeadline", 'terminalAt', record."terminalAt",
           'nativeToolchain', CASE WHEN record."nativeToolchain" <> 'null'::jsonb THEN '{}'::jsonb END,
           'model', CASE WHEN record.model ?| ARRAY['source','localCli'] THEN jsonb_build_object(
               'source', record.model -> 'source',
               'localCli', CASE WHEN (record.model -> 'localCli') <> 'null'::jsonb THEN '{}'::jsonb END
           ) END,
           'request', jsonb_build_object(
               'modelSource', record.request -> 'modelSource',
               'createdByUserId', CASE WHEN record.request ->> 'modelSource' = 'subscription' THEN record.request -> 'createdByUserId' END,
               'localCli', CASE WHEN (record.request -> 'localCli') <> 'null'::jsonb THEN '{}'::jsonb END,
               'executionTarget', CASE WHEN (record.request -> 'executionTarget') ?| ARRAY['kind','machineId'] THEN jsonb_build_object(
                   'kind', record.request #> '{executionTarget,kind}',
                   'machineId', CASE WHEN (record.request #>> '{executionTarget,machineId}') <> '' THEN 'configured'::text END
               ) END,
               'executionCapabilities', CASE WHEN (record.request -> 'executionCapabilities') <> 'null'::jsonb THEN jsonb_build_object(
                   'targetKind', record.request #> '{executionCapabilities,targetKind}',
                   'profile', CASE WHEN (record.request #> '{executionCapabilities,profile,modelSource}') IS NOT NULL
                       THEN jsonb_build_object('modelSource', record.request #> '{executionCapabilities,profile,modelSource}') END
               ) END,
               'frozenFlow', CASE WHEN (record.request #> '{frozenFlow,executionCapabilities}') <> 'null'::jsonb THEN jsonb_build_object('executionCapabilities', jsonb_build_object(
                   'targetKind', record.request #> '{frozenFlow,executionCapabilities,targetKind}',
                   'profile', CASE WHEN (record.request #> '{frozenFlow,executionCapabilities,profile,modelSource}') IS NOT NULL
                       THEN jsonb_build_object('modelSource', record.request #> '{frozenFlow,executionCapabilities,profile,modelSource}') END
               )) END
           ),
           'creation', CASE WHEN record.creation -> 'status' IS NOT NULL THEN jsonb_build_object('status', record.creation -> 'status') END,
           'restore', CASE WHEN record.restore -> 'state' IS NOT NULL THEN jsonb_build_object('state', record.restore -> 'state') END
       )) || jsonb_build_object('finalSnapshot', snapshots.values -> 'final', 'listSnapshot', snapshots.values -> 'list') AS followup_payload
FROM task_orchestration_records AS t
CROSS JOIN LATERAL jsonb_to_record(t.payload) AS record(
    "taskId" jsonb, "workspaceId" jsonb, "sandboxId" jsonb, "runtimeGeneration" jsonb, "activeExecutionGeneration" jsonb,
    "localFrozen" jsonb, lost jsonb, "deletionPending" jsonb, "sandboxDeleted" jsonb, "personalDeadline" jsonb, "terminalAt" jsonb,
    "nativeToolchain" jsonb, model jsonb, request jsonb, creation jsonb, restore jsonb, "finalSnapshot" jsonb, "listSnapshot" jsonb
)
LEFT JOIN LATERAL (
    SELECT jsonb_object_agg(source.kind, jsonb_build_object(
        'taskId', snapshot."taskId", 'workspaceId', snapshot."workspaceId", 'status', snapshot.status,
        'runtimeGeneration', snapshot."runtimeGeneration", 'executionGeneration', snapshot."executionGeneration",
        'questions', questions.values
    )) AS values
    FROM (VALUES ('final', record."finalSnapshot"), ('list', record."listSnapshot")) AS source(kind, payload)
    CROSS JOIN LATERAL jsonb_to_record(source.payload) AS snapshot(
        "taskId" jsonb, "workspaceId" jsonb, status jsonb, "runtimeGeneration" jsonb, "executionGeneration" jsonb, questions jsonb
    )
    LEFT JOIN LATERAL (
        SELECT jsonb_agg(jsonb_build_object(
            'id', item -> 'id', 'state', item -> 'state', 'message', item -> 'message',
            'workspaceId', item -> 'workspaceId', 'userId', item -> 'userId',
            'taskScope', CASE WHEN (item -> 'taskScope') <> 'null'::jsonb THEN jsonb_build_object(
                'taskId', item #> '{taskScope,taskId}', 'executionGeneration', item #> '{taskScope,executionGeneration}'
            ) || CASE WHEN $5::boolean THEN jsonb_build_object(
                'workNodeId', item #> '{taskScope,workNodeId}', 'attempt', item #> '{taskScope,attempt}'
            ) ELSE '{}'::jsonb END END
        ) || CASE WHEN $5::boolean THEN jsonb_build_object(
            'createdAt', item -> 'createdAt', 'schema', item -> 'schema', 'waitState', item -> 'waitState',
            'deliveryState', item -> 'deliveryState', 'revision', item -> 'revision'
        ) ELSE '{}'::jsonb END ORDER BY question.ordinality) AS values
        FROM jsonb_array_elements(CASE
            WHEN $5::boolean AND snapshot.status = '"paused"'::jsonb
                 AND record.request ->> 'modelSource' IS DISTINCT FROM 'subscription' THEN NULLIF(snapshot.questions, 'null'::jsonb)
            WHEN NOT $5::boolean AND jsonb_typeof($4::jsonb -> t.task_id) = 'array' THEN NULLIF(snapshot.questions, 'null'::jsonb)
        END) WITH ORDINALITY AS question(item, ordinality)
        WHERE CASE WHEN $5::boolean THEN item ->> 'state' = 'pending' AND item ->> 'id' <> ''
                   ELSE ($4::jsonb -> t.task_id) ? (item ->> 'id') END
          AND $3 <> '' AND item ->> 'userId' = $3 AND item ->> 'workspaceId' = t.workspace_id
          AND (NULLIF(item -> 'taskScope', 'null'::jsonb) IS NULL OR (
              item #>> '{taskScope,taskId}' = t.task_id AND item #>> '{taskScope,executionGeneration}' = t.active_execution_generation::text
          ))
          AND snapshot."taskId" = to_jsonb(t.task_id) AND snapshot."workspaceId" = to_jsonb(t.workspace_id)
          AND snapshot."executionGeneration" = to_jsonb(t.active_execution_generation)
          AND snapshot."runtimeGeneration" = to_jsonb(t.runtime_generation)
          AND record."deletionPending" IS DISTINCT FROM 'true'::jsonb
          AND record.restore ->> 'state' IS DISTINCT FROM 'preparing'
          AND COALESCE(NULLIF(record.creation ->> 'status', ''), 'succeeded') = 'succeeded'
    ) AS questions ON true
    WHERE source.payload IS NOT NULL
) AS snapshots ON true
WHERE t.workspace_id = $1 AND t.task_id = ANY($2::text[])
  AND (record.request ->> 'modelSource' IS DISTINCT FROM 'subscription' OR ($3 <> '' AND record.request ->> 'createdByUserId' = $3))
