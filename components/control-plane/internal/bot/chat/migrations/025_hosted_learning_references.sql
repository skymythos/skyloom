-- Terminal hosted Assistant turns produce reference-only learning work. No
-- message body, prompt, model output, or credential is copied into this table.
CREATE TABLE IF NOT EXISTS workspace_agent_hosted_learning_refs (
    turn_id text PRIMARY KEY REFERENCES workspace_agent_turns(id) ON DELETE CASCADE,
    conversation_id text NOT NULL REFERENCES workspace_chat_conversations(id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending','leased','succeeded')),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    available_at timestamptz NOT NULL DEFAULT now(),
    lease_token text,
    lease_until timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT workspace_agent_hosted_learning_refs_lease_shape CHECK (
        (state='leased' AND lease_token IS NOT NULL AND lease_until IS NOT NULL)
        OR (state<>'leased' AND lease_token IS NULL AND lease_until IS NULL)
    )
);
CREATE INDEX IF NOT EXISTS workspace_agent_hosted_learning_refs_claim_idx
    ON workspace_agent_hosted_learning_refs(state,available_at,lease_until,turn_id);
CREATE INDEX IF NOT EXISTS workspace_agent_hosted_learning_refs_history_idx
    ON workspace_agent_hosted_learning_refs(user_id,workspace_id,conversation_id,turn_id);

-- Recover terminal work predating this migration. Authorization and turn
-- identity are checked again by the consumer before reading any message.
INSERT INTO workspace_agent_hosted_learning_refs(turn_id,conversation_id,user_id,workspace_id)
SELECT t.id,t.conversation_id,t.user_id,t.workspace_id
FROM workspace_agent_turns t
JOIN workspace_agent_turn_jobs j ON j.turn_id=t.id
JOIN workspace_chat_conversations c ON c.id=t.conversation_id
WHERE c.conversation_type='assistant_chat' AND c.deleted_at IS NULL
  AND t.status IN ('succeeded','failed','canceled')
  AND j.state IN ('succeeded','failed','canceled')
ON CONFLICT (turn_id) DO NOTHING;
