ALTER TABLE workspace_chat_conversations
    ADD COLUMN IF NOT EXISTS action_mode_requested text NOT NULL DEFAULT 'smart_approval',
    ADD COLUMN IF NOT EXISTS action_mode_revision bigint NOT NULL DEFAULT 1;

DO $$ BEGIN
    ALTER TABLE workspace_chat_conversations
        ADD CONSTRAINT workspace_chat_conversations_action_mode_check
        CHECK (action_mode_requested IN ('confirm_each', 'smart_approval', 'automatic'));
EXCEPTION WHEN duplicate_object THEN NULL;
END $$;

DO $$ BEGIN
    ALTER TABLE workspace_chat_conversations
        ADD CONSTRAINT workspace_chat_conversations_action_mode_revision_check
        CHECK (action_mode_revision > 0);
EXCEPTION WHEN duplicate_object THEN NULL;
END $$;

CREATE TABLE IF NOT EXISTS workspace_agent_user_action_modes (
    user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    mode text NOT NULL CHECK (mode IN ('confirm_each', 'smart_approval', 'automatic')),
    revision bigint NOT NULL CHECK (revision > 0),
    updated_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS workspace_agent_workspace_action_modes (
    workspace_id text PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
    maximum_mode text NOT NULL CHECK (maximum_mode IN ('confirm_each', 'smart_approval', 'automatic')),
    revision bigint NOT NULL CHECK (revision > 0),
    updated_at timestamptz NOT NULL
);

DO $$ BEGIN
    IF EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'workspace_agent_action_proposals_kind_check'
          AND conrelid = 'workspace_agent_action_proposals'::regclass
          AND pg_get_constraintdef(oid) NOT LIKE '%development_environment.create%'
    ) THEN
        ALTER TABLE workspace_agent_action_proposals
            DROP CONSTRAINT workspace_agent_action_proposals_kind_check;
        ALTER TABLE workspace_agent_action_proposals
            ADD CONSTRAINT workspace_agent_action_proposals_kind_check
            CHECK (kind IN ('task.create', 'development_environment.create'));
    END IF;
END $$;
