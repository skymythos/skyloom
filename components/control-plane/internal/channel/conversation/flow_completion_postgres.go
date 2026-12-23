package conversation

import "context"

// flowCompletionsSQL 把带 deliverTo 的 Run 终态事件投影到可投递的去向。
// 会话去向要求同一工作区中已启用的群或私聊绑定。成员去向要求该工作区里已经出现过的发送者。
// 已有发件箱行的 Run 被排除，键与 FlowCompletionDedupeKey 的组成部分相同。
const flowCompletionsSQL = `SELECT body, provider, tenant_id FROM (
SELECT event.body, event.received_at, event.id, cb.provider, cb.tenant_id
FROM cowork_events event
JOIN lark_channel_chat_bindings cb ON cb.external_chat_id=event.body->'data'->'deliverTo'->>'externalChatId' AND cb.workspace_id=event.workspace_id AND cb.chat_type IN ('group','direct') AND cb.enabled
WHERE event.body->>'type'=ANY($2) AND COALESCE(event.body->'data'->>'runId','')<>''
  AND COALESCE(event.body->'data'->'deliverTo'->>'externalUserId','')=''
  AND COALESCE(event.body#>>'{data,deliverTo,platformBotId}','')=''
  AND NOT EXISTS (SELECT 1 FROM lark_channel_outbox outbound WHERE outbound.dedupe_key='flow-completed:'||cb.provider||':'||cb.tenant_id||':'||(event.body->'data'->>'runId'))
UNION ALL
SELECT event.body, event.received_at, event.id, msg.provider, msg.tenant_id
FROM cowork_events event
JOIN (SELECT DISTINCT workspace_id, provider, tenant_id, sender_external_id FROM lark_channel_message_bindings WHERE sender_external_id<>'') msg
  ON msg.workspace_id=event.workspace_id AND msg.sender_external_id=event.body->'data'->'deliverTo'->>'externalUserId'
WHERE event.body->>'type'=ANY($2) AND COALESCE(event.body->'data'->>'runId','')<>''
  AND COALESCE(event.body->'data'->'deliverTo'->>'externalChatId','')=''
  AND COALESCE(event.body->'data'->'deliverTo'->>'externalUserId','')<>''
  AND COALESCE(event.body#>>'{data,deliverTo,platformBotId}','')=''
  AND NOT EXISTS (SELECT 1 FROM lark_channel_outbox outbound WHERE outbound.dedupe_key='flow-completed:'||msg.provider||':'||msg.tenant_id||':'||(event.body->'data'->>'runId'))
UNION ALL
SELECT event.body,event.received_at,event.id,'',''
FROM cowork_events event
JOIN cowork_dag_runs current_run ON current_run.workspace_id=event.workspace_id AND current_run.id=event.body#>>'{data,runId}'
WHERE event.source='cowork' AND event.body->>'type'=ANY($2) AND current_run.status IN ('succeeded','failed','canceled')
 AND COALESCE((current_run.body->>'executionGeneration')::bigint,1)=COALESCE((event.body#>>'{data,executionGeneration}')::bigint,0)
 AND COALESCE(event.body#>>'{data,origin,messageId}','')=''
 AND COALESCE(event.body#>>'{data,deliverTo,platformBotId}','')<>''
 AND NOT EXISTS(SELECT 1 FROM lark_channel_outbox o WHERE o.kind='flow.completed' AND convert_from(o.payload,'UTF8')::jsonb->>'workspaceId'=event.workspace_id AND convert_from(o.payload,'UTF8')::jsonb->>'runId'=event.body#>>'{data,runId}' AND convert_from(o.payload,'UTF8')::jsonb->>'platformBotId'=event.body#>>'{data,deliverTo,platformBotId}' AND convert_from(o.payload,'UTF8')::jsonb->>'executionGeneration'=event.body#>>'{data,executionGeneration}')
UNION ALL
SELECT event.body,event.received_at,event.id,event.body#>>'{data,origin,provider}',event.body#>>'{data,origin,tenantId}'
FROM cowork_events event
JOIN cowork_dag_runs current_run ON current_run.workspace_id=event.workspace_id AND current_run.id=event.body#>>'{data,runId}'
WHERE event.source='cowork' AND current_run.status IN ('succeeded','failed','canceled')
 AND COALESCE((current_run.body->>'executionGeneration')::bigint,1)=COALESCE((event.body#>>'{data,executionGeneration}')::bigint,0)
 AND event.body->>'type'=ANY($2) AND event.body#>>'{data,origin,messageId}' IS NOT NULL
 AND NOT EXISTS(SELECT 1 FROM lark_channel_outbox o WHERE o.dedupe_key='flow-completed:'||(event.body#>>'{data,origin,provider}')||':'||(event.body#>>'{data,origin,tenantId}')||':'||(event.body#>>'{data,runId}')||':g'||(event.body#>>'{data,executionGeneration}'))
) candidates ORDER BY received_at, id LIMIT $1`

// ListFlowCompletions 列出还没有发到群中的编排 Run 结果。cowork_events 不存在时
// 返回空列表。
func (repository *PostgresRepository) ListFlowCompletions(ctx context.Context, limit int) ([]FlowCompletion, error) {
	if limit <= 0 {
		return nil, ErrInvalid
	}
	present, err := repository.tableExists(ctx, "cowork_events")
	if err != nil || !present {
		return []FlowCompletion{}, err
	}
	rows, err := repository.pool.Query(ctx, flowCompletionsSQL, limit, flowTerminalEventTypes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []FlowCompletion{}
	for rows.Next() {
		var body []byte
		var provider, tenantID string
		if err = rows.Scan(&body, &provider, &tenantID); err != nil {
			return nil, err
		}
		if completion, ok := ParseFlowCompletion(body); ok {
			completion.Locator.Provider, completion.Locator.TenantID = provider, tenantID
			values = append(values, completion)
		}
	}
	return values, rows.Err()
}
