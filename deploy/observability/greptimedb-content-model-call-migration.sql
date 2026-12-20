-- Existing deployments created fusion_observation_content_v1 before model call
-- identity was persisted. Run this once before enabling the context page's
-- modelCallId-based content association. New environments get the column from
-- greptimedb-content.sql.
ALTER TABLE IF EXISTS fusion_observation_content_v1 ADD COLUMN IF NOT EXISTS model_call_id STRING;
