CREATE TABLE IF NOT EXISTS interaction_items (
 workspace_id text NOT NULL,
 item_id text NOT NULL,
 source_kind text NOT NULL,
 resource_id text NOT NULL,
 state text NOT NULL,
 observed_at timestamptz NOT NULL,
 payload jsonb NOT NULL,
 PRIMARY KEY(workspace_id,item_id)
);
CREATE INDEX IF NOT EXISTS interaction_items_pending ON interaction_items(workspace_id,item_id) WHERE state='pending';
CREATE INDEX IF NOT EXISTS interaction_items_resource ON interaction_items(workspace_id,resource_id,item_id);
CREATE TABLE IF NOT EXISTS interaction_activation (
 source_kind text PRIMARY KEY,
 activated_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO interaction_activation(source_kind) VALUES('task_completion_approval') ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS interaction_item_events (
 event_id text PRIMARY KEY,
 workspace_id text NOT NULL,
 item_id text NOT NULL,
 recipient_user_id text NOT NULL,
 revision bigint NOT NULL,
 observed_at timestamptz NOT NULL,
 delivered boolean NOT NULL DEFAULT false,
 FOREIGN KEY(workspace_id,item_id) REFERENCES interaction_items(workspace_id,item_id)
);
CREATE INDEX IF NOT EXISTS interaction_item_events_pending ON interaction_item_events(observed_at,event_id) WHERE NOT delivered;

ALTER TABLE interaction_item_events ADD COLUMN IF NOT EXISTS available_at timestamptz NOT NULL DEFAULT now();
ALTER TABLE interaction_item_events ADD COLUMN IF NOT EXISTS attempts integer NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS interaction_item_events_available ON interaction_item_events(available_at,event_id) WHERE NOT delivered;
