CREATE TABLE IF NOT EXISTS interaction_notification_plans (
 workspace_id text NOT NULL, source_key text NOT NULL, PRIMARY KEY(workspace_id,source_key)
);
CREATE TABLE IF NOT EXISTS interaction_notification_deliveries (
 id text PRIMARY KEY, workspace_id text NOT NULL, source_key text NOT NULL,target_key text NOT NULL,
 target jsonb NOT NULL,event jsonb NOT NULL,desired_revision bigint NOT NULL,sent_revision bigint NOT NULL DEFAULT 0,
 state text NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','sending','delivered','failed','unknown','suppressed')),
 sending_event jsonb, destination_receipt jsonb, failure_code text NOT NULL DEFAULT '', attempts integer NOT NULL DEFAULT 0,
 lease_token text NOT NULL DEFAULT '',lease_until timestamptz,available_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(workspace_id,source_key,target_key)
);
CREATE INDEX IF NOT EXISTS interaction_notification_deliveries_pending ON interaction_notification_deliveries(available_at) WHERE state IN ('pending','sending','failed','unknown');
