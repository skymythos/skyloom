CREATE UNIQUE INDEX IF NOT EXISTS workspace_agent_turns_proposal_owner_idx
    ON workspace_agent_turns (id, conversation_id, workspace_id, user_id);

CREATE TABLE IF NOT EXISTS workspace_agent_action_proposals (
    id text PRIMARY KEY,
    conversation_id text NOT NULL,
    turn_id text NOT NULL,
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind IN ('task.create')),
    summary text NOT NULL CHECK (char_length(summary) BETWEEN 1 AND 1000),
    payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
    status text NOT NULL CHECK (status IN ('pending', 'approved', 'rejected', 'applied')),
    revision bigint NOT NULL CHECK (revision > 0),
    decision text NULL CHECK (decision IS NULL OR decision IN ('approve', 'reject')),
    decision_key text NULL,
    result jsonb NULL CHECK (result IS NULL OR jsonb_typeof(result) = 'object'),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    decided_at timestamptz NULL,
    applied_at timestamptz NULL,
    CONSTRAINT workspace_agent_action_proposals_turn_owner_fk
        FOREIGN KEY (turn_id, conversation_id, workspace_id, user_id)
        REFERENCES workspace_agent_turns(id, conversation_id, workspace_id, user_id)
        ON DELETE CASCADE,
    CONSTRAINT workspace_agent_action_proposals_decision_shape CHECK (
        (status = 'pending' AND decision IS NULL AND decision_key IS NULL AND decided_at IS NULL AND applied_at IS NULL AND result IS NULL)
        OR (status = 'approved' AND decision = 'approve' AND decision_key IS NOT NULL AND decided_at IS NOT NULL AND applied_at IS NULL AND result IS NULL)
        OR (status = 'rejected' AND decision = 'reject' AND decision_key IS NOT NULL AND decided_at IS NOT NULL AND applied_at IS NULL AND result IS NULL)
        OR (status = 'applied' AND decision = 'approve' AND decision_key IS NOT NULL AND decided_at IS NOT NULL AND applied_at IS NOT NULL AND result IS NOT NULL)
    )
);

CREATE UNIQUE INDEX IF NOT EXISTS workspace_agent_action_proposals_decision_key_idx
    ON workspace_agent_action_proposals (workspace_id, user_id, decision_key)
    WHERE decision_key IS NOT NULL;
CREATE INDEX IF NOT EXISTS workspace_agent_action_proposals_conversation_idx
    ON workspace_agent_action_proposals (conversation_id, created_at, id);
