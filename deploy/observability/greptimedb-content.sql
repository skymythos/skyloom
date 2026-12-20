-- Pre-create this table before enabling FUSION_OBSERVABILITY_CAPTURE_CONTENT.
-- The default OTLP log table is append-only and therefore cannot satisfy
-- per-Run content purge. Raw body is intentionally not full-text indexed.
CREATE TABLE IF NOT EXISTS fusion_observation_content_v1 (
  observed_at TIMESTAMP(9) NOT NULL TIME INDEX,
  workspace_id STRING NOT NULL,
  run_id STRING NOT NULL,
  task_id STRING NOT NULL,
  workload_kind STRING,
  workload_id STRING SKIPPING INDEX,
  trace_id STRING SKIPPING INDEX,
  span_id STRING SKIPPING INDEX,
  model_call_id STRING SKIPPING INDEX,
  content_role STRING INVERTED INDEX,
  content_source STRING,
  message_id STRING,
  content_type STRING,
  work_node_id STRING,
  session_id STRING,
  attempt BIGINT,
  event_sequence BIGINT NOT NULL,
  body STRING,
  size_bytes BIGINT,
  sha256 STRING,
  truncated BIGINT,
  PRIMARY KEY (workspace_id, run_id, task_id, event_sequence)
)
ENGINE=mito
WITH (
  append_mode='false',
  merge_mode='last_row',
  ttl='7d',
  sst_format='flat'
);
