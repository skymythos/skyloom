CREATE TABLE IF NOT EXISTS workspace_agent_memory_evidence_outbox (
    id text PRIMARY KEY,
    turn_id text NOT NULL UNIQUE REFERENCES workspace_agent_turns(id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    conversation_id text NOT NULL REFERENCES workspace_chat_conversations(id) ON DELETE CASCADE,
    user_text text NOT NULL,
    assistant_text text NOT NULL,
    state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending','leased','succeeded','dead')),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    available_at timestamptz NOT NULL,
    lease_owner text,
    lease_until timestamptz,
    last_error text,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE INDEX IF NOT EXISTS workspace_agent_memory_evidence_outbox_claim_idx
ON workspace_agent_memory_evidence_outbox(state,available_at,lease_until,created_at);
