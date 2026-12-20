-- 清理已迁移为内置 CLI + System Skills 的 3 个历史平台 builtin_mcp（skymythos-tasks / skymythos-knowledge / skymythos-projects）残留策略、安装与引用；
-- 严格保留 4 个官方远端预设（context7 / github / linear / jira）及其企业策略。
DO $$
DECLARE
    removed_ids text[] := ARRAY[
        '9597f447-5234-5fea-8a12-3d9d37e1a473',
        '39ddcae2-2f06-5d16-bc3c-822c13fb0379',
        '025adb25-63d5-5515-b072-85c21752cf75'
    ];
    removed_uuids uuid[] := ARRAY[
        '9597f447-5234-5fea-8a12-3d9d37e1a473'::uuid,
        '39ddcae2-2f06-5d16-bc3c-822c13fb0379'::uuid,
        '025adb25-63d5-5515-b072-85c21752cf75'::uuid
    ];
    removed_ref_re text := '^(mcp/)?(9597f447-5234-5fea-8a12-3d9d37e1a473|39ddcae2-2f06-5d16-bc3c-822c13fb0379|025adb25-63d5-5515-b072-85c21752cf75)(@|$)';
BEGIN
    IF to_regclass('marketplace_builtin_mcp_policies') IS NOT NULL THEN
        DELETE FROM marketplace_builtin_mcp_policies WHERE asset_id = ANY(removed_uuids);
    END IF;
    IF to_regclass('marketplace_builtin_mcp_policy_audit') IS NOT NULL THEN
        DELETE FROM marketplace_builtin_mcp_policy_audit WHERE asset_id = ANY(removed_uuids);
    END IF;

    IF to_regclass('skybot_installed_capabilities') IS NOT NULL THEN
        DELETE FROM skybot_installed_capabilities
        WHERE kind = 'mcp' AND capability_id = ANY(removed_ids);
    END IF;

    IF to_regclass('environment_config_environments') IS NOT NULL THEN
        UPDATE environment_config_environments
        SET capabilities = COALESCE((
            SELECT jsonb_agg(elem)
            FROM jsonb_array_elements(capabilities) AS elem
            WHERE COALESCE(elem->>'ref', '') !~ removed_ref_re
        ), '[]'::jsonb)
        WHERE jsonb_typeof(capabilities) = 'array'
          AND EXISTS (
              SELECT 1 FROM jsonb_array_elements(capabilities) AS elem
              WHERE COALESCE(elem->>'ref', '') ~ removed_ref_re
          );
    END IF;
    IF to_regclass('environment_config_templates') IS NOT NULL THEN
        DELETE FROM environment_config_templates WHERE artifact_kind = 'mcp' AND artifact_id = ANY(removed_ids);
    END IF;
    IF to_regclass('environment_config_releases') IS NOT NULL THEN
        DELETE FROM environment_config_releases WHERE artifact_kind = 'mcp' AND artifact_id = ANY(removed_ids);
    END IF;
    IF to_regclass('environment_config_snapshots') IS NOT NULL THEN
        DELETE FROM environment_config_snapshots WHERE artifact_kind = 'mcp' AND artifact_id = ANY(removed_ids);
    END IF;
    IF to_regclass('environment_config_values') IS NOT NULL THEN
        DELETE FROM environment_config_values WHERE artifact_kind = 'mcp' AND artifact_id = ANY(removed_ids);
    END IF;

    IF to_regclass('fusion_employee') IS NOT NULL THEN
        UPDATE fusion_employee
        SET configuration = jsonb_set(
            configuration,
            '{capabilities}',
            COALESCE((
                SELECT jsonb_agg(elem)
                FROM jsonb_array_elements(configuration->'capabilities') AS elem
                WHERE COALESCE(elem->>'assetId', '') <> ALL(removed_ids)
                  AND COALESCE(elem->>'ref', '') !~ removed_ref_re
            ), '[]'::jsonb)
        )
        WHERE jsonb_typeof(configuration) = 'object'
          AND jsonb_typeof(configuration->'capabilities') = 'array'
          AND EXISTS (
              SELECT 1 FROM jsonb_array_elements(configuration->'capabilities') AS elem
              WHERE COALESCE(elem->>'assetId', '') = ANY(removed_ids)
                 OR COALESCE(elem->>'ref', '') ~ removed_ref_re
          );
    END IF;

    IF to_regclass('autopilot_managed_agents') IS NOT NULL THEN
        UPDATE autopilot_managed_agents
        SET body = jsonb_set(
            body,
            '{mcpBindings}',
            COALESCE((
                SELECT jsonb_agg(elem)
                FROM jsonb_array_elements(body->'mcpBindings') AS elem
                WHERE COALESCE(elem->>'mcpId', '') <> ALL(removed_ids)
            ), '[]'::jsonb)
        )
        WHERE jsonb_typeof(body) = 'object'
          AND jsonb_typeof(body->'mcpBindings') = 'array'
          AND EXISTS (
              SELECT 1 FROM jsonb_array_elements(body->'mcpBindings') AS elem
              WHERE COALESCE(elem->>'mcpId', '') = ANY(removed_ids)
          );
    END IF;
    IF to_regclass('autopilot_managed_agent_versions') IS NOT NULL THEN
        UPDATE autopilot_managed_agent_versions
        SET body = jsonb_set(
            body,
            '{snapshot,mcpBindings}',
            COALESCE((
                SELECT jsonb_agg(elem)
                FROM jsonb_array_elements(body->'snapshot'->'mcpBindings') AS elem
                WHERE COALESCE(elem->>'mcpId', '') <> ALL(removed_ids)
            ), '[]'::jsonb)
        )
        WHERE jsonb_typeof(body) = 'object'
          AND jsonb_typeof(body->'snapshot') = 'object'
          AND jsonb_typeof(body->'snapshot'->'mcpBindings') = 'array'
          AND EXISTS (
              SELECT 1 FROM jsonb_array_elements(body->'snapshot'->'mcpBindings') AS elem
              WHERE COALESCE(elem->>'mcpId', '') = ANY(removed_ids)
          );
    END IF;

    IF to_regclass('workflow_stage_definitions') IS NOT NULL THEN
        UPDATE workflow_stage_definitions
        SET draft = jsonb_set(
            draft,
            '{spec,mcp}',
            COALESCE((
                SELECT jsonb_agg(elem)
                FROM jsonb_array_elements(draft->'spec'->'mcp') AS elem
                WHERE COALESCE(elem #>> '{}', '') !~ removed_ref_re
            ), '[]'::jsonb)
        )
        WHERE jsonb_typeof(draft) = 'object'
          AND jsonb_typeof(draft->'spec') = 'object'
          AND jsonb_typeof(draft->'spec'->'mcp') = 'array'
          AND EXISTS (
              SELECT 1 FROM jsonb_array_elements(draft->'spec'->'mcp') AS elem
              WHERE COALESCE(elem #>> '{}', '') ~ removed_ref_re
          );
    END IF;
    IF to_regclass('workflow_stage_releases') IS NOT NULL THEN
        UPDATE workflow_stage_releases
        SET spec = jsonb_set(
            spec,
            '{mcp}',
            COALESCE((
                SELECT jsonb_agg(elem)
                FROM jsonb_array_elements(spec->'mcp') AS elem
                WHERE COALESCE(elem #>> '{}', '') !~ removed_ref_re
            ), '[]'::jsonb)
        )
        WHERE jsonb_typeof(spec) = 'object'
          AND jsonb_typeof(spec->'mcp') = 'array'
          AND EXISTS (
              SELECT 1 FROM jsonb_array_elements(spec->'mcp') AS elem
              WHERE COALESCE(elem #>> '{}', '') ~ removed_ref_re
          );
    END IF;

    IF to_regclass('workflow_flow_definitions') IS NOT NULL THEN
        UPDATE workflow_flow_definitions
        SET draft = jsonb_set(
            draft,
            '{spec,worknodes}',
            COALESCE((
                SELECT jsonb_agg(
                    CASE
                        WHEN jsonb_typeof(wn->'mcp') = 'array' THEN jsonb_set(
                            wn,
                            '{mcp}',
                            COALESCE((
                                SELECT jsonb_agg(m)
                                FROM jsonb_array_elements(wn->'mcp') AS m
                                WHERE COALESCE(m #>> '{}', '') !~ removed_ref_re
                            ), '[]'::jsonb)
                        )
                        ELSE wn
                    END
                )
                FROM jsonb_array_elements(draft->'spec'->'worknodes') AS wn
            ), '[]'::jsonb)
        )
        WHERE jsonb_typeof(draft) = 'object'
          AND jsonb_typeof(draft->'spec') = 'object'
          AND jsonb_typeof(draft->'spec'->'worknodes') = 'array'
          AND EXISTS (
              SELECT 1
              FROM jsonb_array_elements(draft->'spec'->'worknodes') AS wn,
                   jsonb_array_elements(wn->'mcp') AS m
              WHERE jsonb_typeof(wn->'mcp') = 'array'
                AND COALESCE(m #>> '{}', '') ~ removed_ref_re
          );
    END IF;
    IF to_regclass('workflow_flow_releases') IS NOT NULL THEN
        UPDATE workflow_flow_releases
        SET spec = jsonb_set(
            spec,
            '{worknodes}',
            COALESCE((
                SELECT jsonb_agg(
                    CASE
                        WHEN jsonb_typeof(wn->'mcp') = 'array' THEN jsonb_set(
                            wn,
                            '{mcp}',
                            COALESCE((
                                SELECT jsonb_agg(m)
                                FROM jsonb_array_elements(wn->'mcp') AS m
                                WHERE COALESCE(m #>> '{}', '') !~ removed_ref_re
                            ), '[]'::jsonb)
                        )
                        ELSE wn
                    END
                )
                FROM jsonb_array_elements(spec->'worknodes') AS wn
            ), '[]'::jsonb)
        )
        WHERE jsonb_typeof(spec) = 'object'
          AND jsonb_typeof(spec->'worknodes') = 'array'
          AND EXISTS (
              SELECT 1
              FROM jsonb_array_elements(spec->'worknodes') AS wn,
                   jsonb_array_elements(wn->'mcp') AS m
              WHERE jsonb_typeof(wn->'mcp') = 'array'
                AND COALESCE(m #>> '{}', '') ~ removed_ref_re
          );
    END IF;
END
$$;
