CREATE TABLE IF NOT EXISTS workflow_planning_requests (
 workspace_id TEXT NOT NULL,
 request_id TEXT NOT NULL,
 record JSONB NOT NULL,
 PRIMARY KEY(workspace_id,request_id)
);
CREATE TABLE IF NOT EXISTS workflow_planning_outbox (
 event_id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL,
 request_id TEXT NOT NULL,
 receipt JSONB NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 UNIQUE(workspace_id,request_id),
 FOREIGN KEY(workspace_id,request_id) REFERENCES workflow_planning_requests(workspace_id,request_id)
);
