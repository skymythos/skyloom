-- 自动协作运行的权威在 CP PG；本地角色成员仍由 SQLite collaboration 水位覆盖。
-- BEFORE DELETE 在级联删除前捕获父级 owner。子行在父行已不可见时不重复发布，父行本身已失效。
CREATE OR REPLACE FUNCTION console_state_collaboration_scope(value jsonb, relation text)
RETURNS TABLE(user_id text,workspace_id text) LANGUAGE plpgsql AS $$
BEGIN
    IF relation='collaboration_roots' THEN
        RETURN QUERY SELECT value->>'owner_user_id',value->>'workspace_id';
    ELSE
        RETURN QUERY SELECT r.owner_user_id,r.workspace_id FROM collaboration_roots r WHERE r.id=value->>'root_id';
    END IF;
END $$;

CREATE OR REPLACE FUNCTION console_state_collaboration_changed() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE value jsonb; previous jsonb; selected text[]; owner_id text; workspace text; old_owner text; old_workspace text;
BEGIN
    IF TG_OP='DELETE' THEN value:=to_jsonb(OLD); ELSE value:=to_jsonb(NEW); END IF;
    IF TG_OP='UPDATE' THEN
        previous:=to_jsonb(OLD);
        IF TG_TABLE_NAME='collaboration_outbox' THEN
            selected:=ARRAY['id','root_id','event_type','delegation_id','created_at'];
        ELSIF TG_TABLE_NAME='collaboration_delegations' THEN
            selected:=ARRAY['root_id','id','target_agent_id','target_session_id','execution_id','exec_id','exec_kind','state','last_error','created_at','updated_at'];
        END IF;
        IF selected IS NOT NULL THEN
            IF (SELECT jsonb_object_agg(key,val) FROM jsonb_each(value) AS item(key,val) WHERE key=ANY(selected))
                IS NOT DISTINCT FROM (SELECT jsonb_object_agg(key,val) FROM jsonb_each(previous) AS item(key,val) WHERE key=ANY(selected)) THEN
                RETURN NEW;
            END IF;
        ELSIF (value-ARRAY['authority_checked_at','lease_owner','lease_until'])
            IS NOT DISTINCT FROM (previous-ARRAY['authority_checked_at','lease_owner','lease_until']) THEN
            RETURN NEW;
        END IF;
    END IF;
    SELECT s.user_id,s.workspace_id INTO owner_id,workspace FROM console_state_collaboration_scope(value,TG_TABLE_NAME) s;
    IF owner_id IS NOT NULL AND workspace IS NOT NULL THEN
        PERFORM console_state_mark('chat.roles',owner_id,workspace);
    END IF;
    IF TG_OP='UPDATE' THEN
        SELECT s.user_id,s.workspace_id INTO old_owner,old_workspace FROM console_state_collaboration_scope(previous,TG_TABLE_NAME) s;
        IF old_owner IS NOT NULL AND old_workspace IS NOT NULL AND (old_owner,old_workspace) IS DISTINCT FROM (owner_id,workspace) THEN
            PERFORM console_state_mark('chat.roles',old_owner,old_workspace);
        END IF;
    END IF;
    IF TG_OP='DELETE' THEN RETURN OLD; ELSE RETURN NEW; END IF;
END $$;
