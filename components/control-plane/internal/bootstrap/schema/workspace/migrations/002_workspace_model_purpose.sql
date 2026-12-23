CREATE TABLE IF NOT EXISTS workspace_model_purpose_selections (
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    purpose text NOT NULL CHECK (purpose IN ('workspace-agent')),
    model_key text NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    updated_by uuid NOT NULL REFERENCES users(id),
    updated_at timestamptz NOT NULL,
    PRIMARY KEY(workspace_id,purpose)
);

-- Preserve a previously valid single Agent policy during the transition. A
-- Workspace with multiple legacy enabled policies needs an administrator to
-- make an explicit, unambiguous purpose selection instead of guessing.
WITH legacy AS (
    SELECT workspace_id, min(model_key) AS model_key
    FROM workspace_model_policies
    WHERE enabled AND model_key LIKE 'workspace-agent:%' AND model_key <> 'workspace-agent:'
    GROUP BY workspace_id
    HAVING count(*) = 1
)
INSERT INTO workspace_model_purpose_selections(workspace_id,purpose,model_key,revision,updated_by,updated_at)
SELECT policy.workspace_id, 'workspace-agent', substring(policy.model_key FROM '^workspace-agent:(.+)$'), policy.revision, policy.updated_by, policy.updated_at
FROM workspace_model_policies AS policy
JOIN legacy ON legacy.workspace_id = policy.workspace_id AND legacy.model_key = policy.model_key
ON CONFLICT (workspace_id,purpose) DO NOTHING;
