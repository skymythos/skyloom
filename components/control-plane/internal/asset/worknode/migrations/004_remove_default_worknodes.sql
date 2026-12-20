-- 清理各工作区未被人工修改且未被存量 Flow 引用的旧版内置默认 WorkNode，并移除防种子复活墓碑表。
DO $$
BEGIN
    CREATE TEMP TABLE retired_default_worknodes (
        workspace_id TEXT NOT NULL,
        name TEXT NOT NULL,
        PRIMARY KEY (workspace_id, name)
    ) ON COMMIT DROP;

    INSERT INTO retired_default_worknodes (workspace_id, name)
    SELECT d.workspace_id, d.name
    FROM workflow_stage_definitions d
    WHERE d.name IN ('understand-requirement', 'implement-change', 'independent-review', 'prepare-delivery')
      AND d.draft IS NULL
      AND d.scope = 'workspace_private'
      AND d.tag_revision = 1
      AND d.created_by = ''
      AND d.updated_by = ''
      AND d.created_at = ''
      AND d.updated_at = ''
      AND (SELECT count(*) FROM workflow_stage_releases r
           WHERE r.workspace_id = d.workspace_id AND r.name = d.name) = 1
      AND EXISTS (
          SELECT 1 FROM workflow_stage_releases r
          WHERE r.workspace_id = d.workspace_id
            AND r.name = d.name
            AND r.notes = '当前稳定版本'
            AND (
                (r.name = 'understand-requirement' AND r.version = '1.2.0' AND r.digest = 'cd5ed911d707aaebee519bd541c668afee0aa81cdab114dd78b007a2e8a14366')
                OR (r.name = 'implement-change' AND r.version = '2.4.1' AND r.digest = 'c0f76f0767b3955561c86638600139c31405280f1514c58ec6313209f42adf9d')
                OR (r.name = 'independent-review' AND r.version = '1.8.0' AND r.digest = '0f536cd10c9a4907fd1ef625ce1316b90dae41477d4e9677b7088d33f675e554')
                OR (r.name = 'prepare-delivery' AND r.version = '1.3.2' AND r.digest = '8840b02703a5ac9d20c873d8ebe2ce268af8342f78c412e59592d4371a031453')
            )
      )
      AND NOT EXISTS (
          SELECT 1 FROM workflow_stage_tags t
          WHERE t.workspace_id = d.workspace_id
            AND t.name = d.name
            AND t.tag <> 'latest'
      );

    IF to_regclass('workflow_flow_definitions') IS NOT NULL THEN
        DELETE FROM retired_default_worknodes r
        WHERE EXISTS (
            SELECT 1
            FROM workflow_flow_definitions f,
                 jsonb_array_elements(f.draft->'spec'->'worknodes') wn
            WHERE f.draft IS NOT NULL
              AND jsonb_typeof(f.draft->'spec'->'worknodes') = 'array'
              AND wn->'template'->>'name' = r.name
              AND COALESCE(NULLIF(wn->'template'->>'workspaceId', ''), f.workspace_id) = r.workspace_id
        );
    END IF;

    IF to_regclass('workflow_flow_releases') IS NOT NULL THEN
        DELETE FROM retired_default_worknodes r
        WHERE EXISTS (
            SELECT 1
            FROM workflow_flow_releases fr,
                 jsonb_array_elements(fr.spec->'worknodes') wn
            WHERE jsonb_typeof(fr.spec->'worknodes') = 'array'
              AND wn->'template'->>'name' = r.name
              AND COALESCE(NULLIF(wn->'template'->>'workspaceId', ''), fr.workspace_id) = r.workspace_id
        );
    END IF;

    DELETE FROM workflow_stage_tags t
    USING retired_default_worknodes r
    WHERE t.workspace_id = r.workspace_id AND t.name = r.name;

    DELETE FROM workflow_stage_releases rel
    USING retired_default_worknodes r
    WHERE rel.workspace_id = r.workspace_id AND rel.name = r.name;

    DELETE FROM workflow_stage_definitions d
    USING retired_default_worknodes r
    WHERE d.workspace_id = r.workspace_id AND d.name = r.name;

    DROP TABLE IF EXISTS workflow_stage_deletions;
END
$$;
