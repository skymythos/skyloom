CREATE DATABASE IF NOT EXISTS otel;

CREATE TABLE IF NOT EXISTS otel.fusion_observations_core
(
    workspace_id String CODEC(ZSTD(1)),
    task_id String CODEC(ZSTD(1)),
    trace_id String CODEC(ZSTD(1)),
    span_id String CODEC(ZSTD(1)),
    parent_span_id String CODEC(ZSTD(1)),
    span_name LowCardinality(String) CODEC(ZSTD(1)),
    timestamp DateTime64(9) CODEC(Delta, ZSTD(1)),
    duration_ns UInt64 CODEC(T64, ZSTD(1)),
    status LowCardinality(String) CODEC(ZSTD(1)),
    task_status LowCardinality(String) CODEC(ZSTD(1)),
    flow_id String CODEC(ZSTD(1)),
    flow_version String CODEC(ZSTD(1)),
    work_node_id String CODEC(ZSTD(1)),
    stage_title String CODEC(ZSTD(1)),
    stage_attempt UInt16 CODEC(T64, ZSTD(1)),
    session_id String CODEC(ZSTD(1)),
    tool_call_id String CODEC(ZSTD(1)),
    tool_name LowCardinality(String) CODEC(ZSTD(1)),
    agent_name LowCardinality(String) CODEC(ZSTD(1)),
    provider_id LowCardinality(String) CODEC(ZSTD(1)),
    model_id LowCardinality(String) CODEC(ZSTD(1)),
    input_tokens UInt64 CODEC(T64, ZSTD(1)),
    output_tokens UInt64 CODEC(T64, ZSTD(1)),
    unclassified_tokens UInt64 CODEC(T64, ZSTD(1)),
    reasoning_tokens UInt64 CODEC(T64, ZSTD(1)),
    cache_read_tokens UInt64 CODEC(T64, ZSTD(1)),
    cache_write_tokens UInt64 CODEC(T64, ZSTD(1)),
    estimated_cost_usd Float64 CODEC(Gorilla, ZSTD(1)),
    cost_source LowCardinality(String) CODEC(ZSTD(1)),
    cost_currency LowCardinality(String) CODEC(ZSTD(1)),
    cost_release_id String CODEC(ZSTD(1)),
    cost_input_usd Float64 CODEC(Gorilla, ZSTD(1)),
    cost_output_usd Float64 CODEC(Gorilla, ZSTD(1)),
    cost_reasoning_usd Float64 CODEC(Gorilla, ZSTD(1)),
    cost_cache_read_usd Float64 CODEC(Gorilla, ZSTD(1)),
    cost_cache_write_usd Float64 CODEC(Gorilla, ZSTD(1)),
    input_preview String CODEC(ZSTD(3)),
    output_preview String CODEC(ZSTD(3)),
    input_bytes UInt32 CODEC(T64, ZSTD(1)),
    output_bytes UInt32 CODEC(T64, ZSTD(1)),
    input_truncated UInt8 CODEC(T64, ZSTD(1)),
    output_truncated UInt8 CODEC(T64, ZSTD(1))
)
ENGINE = MergeTree
PARTITION BY toYYYYMM(timestamp)
ORDER BY (workspace_id, toDate(timestamp), task_id, trace_id, timestamp, span_id)
TTL toDateTime(timestamp) + INTERVAL 30 DAY DELETE;

DROP VIEW IF EXISTS otel.fusion_observations_core_mv;

CREATE MATERIALIZED VIEW otel.fusion_observations_core_mv
TO otel.fusion_observations_core
AS SELECT
    SpanAttributes['fusion.workspace.id'] AS workspace_id,
    SpanAttributes['fusion.task.id'] AS task_id,
    TraceId AS trace_id,
    SpanId AS span_id,
    ParentSpanId AS parent_span_id,
    SpanName AS span_name,
    Timestamp AS timestamp,
    Duration AS duration_ns,
    StatusCode AS status,
    SpanAttributes['fusion.task.status'] AS task_status,
    SpanAttributes['fusion.flow.id'] AS flow_id,
    SpanAttributes['fusion.flow.version'] AS flow_version,
    SpanAttributes['fusion.worknode.id'] AS work_node_id,
    SpanAttributes['fusion.stage.title'] AS stage_title,
    toUInt16OrZero(SpanAttributes['fusion.stage.attempt']) AS stage_attempt,
    SpanAttributes['fusion.session.id'] AS session_id,
    SpanAttributes['fusion.tool.call_id'] AS tool_call_id,
    SpanAttributes['gen_ai.tool.name'] AS tool_name,
    SpanAttributes['gen_ai.agent.name'] AS agent_name,
    SpanAttributes['gen_ai.provider.name'] AS provider_id,
    SpanAttributes['gen_ai.request.model'] AS model_id,
    toUInt64OrZero(SpanAttributes['gen_ai.usage.input_tokens']) AS input_tokens,
    toUInt64OrZero(SpanAttributes['gen_ai.usage.output_tokens']) AS output_tokens,
    toUInt64OrZero(SpanAttributes['fusion.gen_ai.usage.unclassified_tokens']) AS unclassified_tokens,
    toUInt64OrZero(SpanAttributes['fusion.gen_ai.usage.reasoning_tokens']) AS reasoning_tokens,
    toUInt64OrZero(SpanAttributes['fusion.gen_ai.usage.cache_read_tokens']) AS cache_read_tokens,
    toUInt64OrZero(SpanAttributes['fusion.gen_ai.usage.cache_write_tokens']) AS cache_write_tokens,
    toFloat64OrZero(SpanAttributes['fusion.gen_ai.cost.total_usd']) AS estimated_cost_usd,
    SpanAttributes['fusion.gen_ai.cost.source'] AS cost_source,
    SpanAttributes['fusion.gen_ai.cost.currency'] AS cost_currency,
    SpanAttributes['fusion.gen_ai.cost.release_id'] AS cost_release_id,
    toFloat64OrZero(SpanAttributes['fusion.gen_ai.cost.input_usd']) AS cost_input_usd,
    toFloat64OrZero(SpanAttributes['fusion.gen_ai.cost.output_usd']) AS cost_output_usd,
    toFloat64OrZero(SpanAttributes['fusion.gen_ai.cost.reasoning_usd']) AS cost_reasoning_usd,
    toFloat64OrZero(SpanAttributes['fusion.gen_ai.cost.cache_read_usd']) AS cost_cache_read_usd,
    toFloat64OrZero(SpanAttributes['fusion.gen_ai.cost.cache_write_usd']) AS cost_cache_write_usd,
    leftUTF8(SpanAttributes['gen_ai.input.messages'], 2048) AS input_preview,
    leftUTF8(SpanAttributes['gen_ai.output.messages'], 2048) AS output_preview,
    toUInt32OrZero(SpanAttributes['fusion.gen_ai.input.bytes']) AS input_bytes,
    toUInt32OrZero(SpanAttributes['fusion.gen_ai.output.bytes']) AS output_bytes,
    toUInt8(SpanAttributes['fusion.gen_ai.input.truncated'] = 'true') AS input_truncated,
    toUInt8(SpanAttributes['fusion.gen_ai.output.truncated'] = 'true') AS output_truncated
FROM otel.otel_traces
WHERE ServiceName = 'fusion-runner-controller'
  AND SpanAttributes['fusion.workspace.id'] != ''
  AND SpanAttributes['fusion.task.id'] != '';
