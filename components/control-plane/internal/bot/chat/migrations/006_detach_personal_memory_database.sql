ALTER TABLE workspace_agent_turns
    DROP CONSTRAINT IF EXISTS workspace_agent_turns_personal_memory_owner_fk;

DROP INDEX IF EXISTS personal_memory_snapshots_id_user_idx;
