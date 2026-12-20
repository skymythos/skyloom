-- 删除个人同步源时由外键清理 bindings、runs 和 run items。
DELETE FROM skill_sync_sources AS source
WHERE source.scope = 'self'
   OR EXISTS (SELECT 1 FROM skill_sync_bindings AS binding
              WHERE binding.source_id = source.id AND binding.capability_id LIKE 'self:%')
   OR EXISTS (SELECT 1 FROM skill_sync_runs AS run
              JOIN skill_sync_run_items AS item ON item.run_id = run.id
              WHERE run.source_id = source.id AND item.capability_id LIKE 'self:%');

ALTER TABLE skill_sync_sources DROP CONSTRAINT IF EXISTS skill_sync_sources_scope_check;
ALTER TABLE skill_sync_sources ADD CONSTRAINT skill_sync_sources_scope_check
    CHECK (scope IN ('public', 'workspace_private'));
ALTER TABLE skill_sync_sources DROP CONSTRAINT IF EXISTS skill_sync_sources_check;
ALTER TABLE skill_sync_sources ADD CONSTRAINT skill_sync_sources_check
    CHECK (scope = 'public' OR (scope = 'workspace_private' AND workspace_id IS NOT NULL));
ALTER TABLE skill_sync_sources DROP CONSTRAINT IF EXISTS skill_sync_sources_owner_user_id_check;


ALTER TABLE skill_sync_bindings DROP CONSTRAINT IF EXISTS skill_sync_binding_active_identity;
ALTER TABLE skill_sync_bindings ADD CONSTRAINT skill_sync_binding_active_identity
    CHECK (capability_id NOT LIKE 'self:%');
ALTER TABLE skill_sync_run_items DROP CONSTRAINT IF EXISTS skill_sync_item_active_identity;
ALTER TABLE skill_sync_run_items ADD CONSTRAINT skill_sync_item_active_identity
    CHECK (capability_id NOT LIKE 'self:%');
