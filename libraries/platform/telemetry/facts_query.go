package observability

const factColumns = "occurred_at,workspace_id,execution_id,event_id,kind,node_id,agent_id,attempt_id,model_id,provider_id,input_tokens,output_tokens,unclassified_tokens,reasoning_tokens,cache_read_tokens,cache_write_tokens,cost_micros,cost_known,usage_known,cost_source,price_release_id,active_millis,complete,source_generation,source_sequence,quantity"

// 回退总量只覆盖同一个会话和 Attempt；独立 Agent 的用量不能互相屏蔽。
const selectedFactsSQL = `,
 fallback AS (SELECT *,ROW_NUMBER() OVER (PARTITION BY execution_id,node_id,agent_id,attempt_id ORDER BY source_generation DESC,source_sequence DESC,occurred_at DESC,event_id DESC) AS position FROM source WHERE kind='fallback_usage'),
 legacy AS (SELECT *,ROW_NUMBER() OVER (PARTITION BY execution_id,node_id ORDER BY source_generation DESC,source_sequence DESC,occurred_at DESC,event_id DESC) AS position FROM source WHERE kind='legacy_usage'),
 selected AS (
 SELECT ` + factColumns + ` FROM source WHERE kind IN ('usage','baseline_usage','tool','turn','timing','seal')
 UNION ALL SELECT ` + factColumns + ` FROM fallback f WHERE position=1 AND NOT EXISTS
 (SELECT 1 FROM source s WHERE s.kind IN ('usage','baseline_usage') AND s.execution_id=f.execution_id AND s.node_id=f.node_id AND s.agent_id=f.agent_id AND s.attempt_id=f.attempt_id)
 UNION ALL SELECT ` + factColumns + ` FROM legacy l WHERE position=1 AND NOT EXISTS
 (SELECT 1 FROM source s WHERE s.kind IN ('usage','baseline_usage','fallback_usage') AND s.execution_id=l.execution_id AND (l.node_id='' OR s.node_id=l.node_id))
 UNION ALL SELECT ` + factColumns + ` FROM source l WHERE l.kind IN ('legacy_tool','legacy_turn') AND NOT EXISTS
 (SELECT 1 FROM source s WHERE s.execution_id=l.execution_id AND ((l.kind='legacy_tool' AND s.kind='tool') OR (l.kind='legacy_turn' AND s.kind='turn')))
 ),
 calls AS (SELECT execution_id,node_id,agent_id,attempt_id,model_id,provider_id,
 SUM(CASE WHEN kind IN ('usage','legacy_usage','fallback_usage','baseline_usage') THEN 1 ELSE 0 END) AS calls,
 SUM(CASE WHEN kind IN ('tool','legacy_tool') THEN quantity ELSE 0 END) AS tool_calls,
 SUM(CASE WHEN kind IN ('turn','legacy_turn') THEN quantity ELSE 0 END) AS turns,
 SUM(CASE WHEN kind IN ('usage','legacy_usage','fallback_usage','baseline_usage') AND usage_known=false THEN 1 ELSE 0 END) AS unknown_usage,
 SUM(CASE WHEN kind IN ('usage','legacy_usage','fallback_usage','baseline_usage') AND cost_known=false THEN 1 ELSE 0 END) AS unknown_costs,
 SUM(input_tokens) AS input_tokens,SUM(output_tokens) AS output_tokens,SUM(unclassified_tokens) AS unclassified_tokens,SUM(reasoning_tokens) AS reasoning_tokens,
 SUM(cache_read_tokens) AS cache_read_tokens,SUM(cache_write_tokens) AS cache_write_tokens,SUM(cost_micros) AS call_cost_micros
 FROM selected GROUP BY execution_id,node_id,agent_id,attempt_id,model_id,provider_id),
 costs AS (SELECT execution_id,node_id,agent_id,attempt_id,model_id,provider_id,cost_micros,ROW_NUMBER() OVER
 (PARTITION BY execution_id,node_id,agent_id,attempt_id,model_id,provider_id ORDER BY source_generation DESC,source_sequence DESC,occurred_at DESC,event_id DESC) AS position FROM source WHERE kind='cost_total' AND cost_known=true),
 scoped AS (SELECT c.*,COALESCE(t.cost_micros,c.call_cost_micros) AS cost_micros,
 CASE WHEN t.cost_micros IS NOT NULL THEN 0 ELSE c.unknown_costs END AS unknown_call_costs
 FROM calls c LEFT JOIN costs t ON c.execution_id=t.execution_id AND c.node_id=t.node_id AND c.agent_id=t.agent_id AND c.attempt_id=t.attempt_id AND c.model_id=t.model_id AND c.provider_id=t.provider_id AND t.position=1),
 timing AS (SELECT execution_id,CASE WHEN kind='timing' THEN active_millis ELSE NULL END AS active_millis,complete,usage_known AS usage_covered,cost_known AS cost_covered,source_generation,source_sequence,
 ROW_NUMBER() OVER (PARTITION BY execution_id ORDER BY source_generation DESC,source_sequence DESC,complete DESC,occurred_at DESC,event_id DESC) AS position FROM source WHERE kind IN ('timing','seal'))`

func factsQuery(where, group string) string {
	return `WITH source AS (SELECT ` + factColumns + ` FROM fusion_execution_facts_v1 WHERE ` + where + `)` + selectedFactsSQL + `,
 totals AS (SELECT ` + group + `,SUM(calls) AS calls,SUM(turns) AS turns,SUM(tool_calls) AS tool_calls,
 SUM(input_tokens) AS input_tokens,SUM(output_tokens) AS output_tokens,SUM(unclassified_tokens) AS unclassified_tokens,SUM(reasoning_tokens) AS reasoning_tokens,
 SUM(cache_read_tokens) AS cache_read_tokens,SUM(cache_write_tokens) AS cache_write_tokens,SUM(cost_micros) AS cost_micros,
 SUM(unknown_usage) AS unknown_usage,SUM(unknown_call_costs) AS unknown_costs FROM scoped GROUP BY ` + group + `)
 SELECT totals.*,timing.active_millis,timing.complete,timing.usage_covered,timing.cost_covered,timing.source_generation,timing.source_sequence
 FROM totals LEFT JOIN timing ON totals.execution_id=timing.execution_id AND timing.position=1`
}
