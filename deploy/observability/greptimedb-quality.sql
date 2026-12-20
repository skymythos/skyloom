CREATE TABLE IF NOT EXISTS fusion_knowledge_events_v1 (
  occurred_at TIMESTAMP(9) NOT NULL TIME INDEX,
  observed_at TIMESTAMP(9),
  workspace_id STRING NOT NULL,
  organization_id STRING,
  event_id STRING NOT NULL,
  event_name STRING INVERTED INDEX,
  schema_version BIGINT,
  task_id STRING SKIPPING INDEX,
  run_id STRING SKIPPING INDEX,
  flow_id STRING SKIPPING INDEX,
  evidence_id STRING SKIPPING INDEX,
  report_id STRING SKIPPING INDEX,
  evaluation_source STRING,
  outcome STRING,
  knowledge_base_ids STRING,
  event_json STRING,
  PRIMARY KEY (workspace_id, event_id)
)
ENGINE=mito
WITH (
  append_mode='false',
  merge_mode='last_row',
  ttl='30d',
  sst_format='flat'
);
