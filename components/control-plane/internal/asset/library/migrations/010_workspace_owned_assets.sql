-- 同一事务清理被移除的范围并收紧约束。升级时不根据作者的成员关系推断归属。
DO $$
BEGIN
    LOCK TABLE marketplace_assets IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid='marketplace_assets'::regclass
               AND conname='marketplace_assets_shared_scope_check') THEN
        RETURN;
    END IF;

    -- 旧版本可在没有用户操作的情况下按成员关系把草稿标为 workspace。
    -- 显式保存或发布到共享范围的资产已有独立的事件或发布版本。
    CREATE TEMP TABLE retired_marketplace_assets ON COMMIT DROP AS
    SELECT a.id FROM marketplace_assets a WHERE a.current_scope='self' OR (
        (EXISTS (SELECT 1 FROM marketplace_asset_aliases x WHERE x.asset_id=a.id AND x.scope='self')
         OR EXISTS (SELECT 1 FROM marketplace_asset_events e WHERE e.asset_id=a.id AND e.action='asset.created' AND e.details->>'scope'='self'))
        AND NOT EXISTS (SELECT 1 FROM marketplace_asset_events e WHERE e.asset_id=a.id
            AND e.details->>'scope' IN ('workspace','public'))
        AND NOT EXISTS (SELECT 1 FROM marketplace_asset_releases r WHERE r.asset_id=a.id AND r.scope IN ('workspace','public'))
    );
    CREATE UNIQUE INDEX ON retired_marketplace_assets(id);
    IF to_regclass('http_idempotency_records') IS NOT NULL THEN
        DELETE FROM http_idempotency_records i
        WHERE i.operation_id IN ('/api/v1/marketplace/asset-create-self','platform-assistant:marketplaceAssetCreateSelf')
            OR ((i.operation_id ~ '^/api/v1/(marketplace|capability|skill[^/]*)/'
                 OR i.operation_id ~ '^platform-assistant:(marketplace|capability|skill)')
                AND (encode(i.response_body,'escape') ~ '"(scope|fromScope|targetScope)"[[:space:]]*:[[:space:]]*"self"|"self[:/]'
                     OR EXISTS (SELECT 1 FROM retired_marketplace_assets r
                         WHERE position(convert_to(r.id::text,'UTF8') IN i.response_body)>0)));
    END IF;
    IF to_regclass('environment_config_templates') IS NOT NULL THEN
        -- 删除绑定失效资产或版本的副本。账户环境变量没有资产 ID。
        CREATE TEMP TABLE retired_configuration_targets ON COMMIT DROP AS
        SELECT id::text AS asset_id, NULL::text AS version FROM retired_marketplace_assets
        UNION ALL SELECT asset_id::text,version FROM marketplace_asset_releases WHERE scope='self';
        DELETE FROM environment_config_templates c WHERE c.artifact_kind IN ('skill','mcp','agent')
            AND (c.artifact_id LIKE 'self:%' OR EXISTS (SELECT 1 FROM retired_configuration_targets t
                WHERE t.asset_id=c.artifact_id AND (t.version IS NULL OR t.version=c.artifact_version)));
        DELETE FROM environment_config_releases c WHERE c.artifact_kind IN ('skill','mcp','agent')
            AND (c.artifact_id LIKE 'self:%' OR EXISTS (SELECT 1 FROM retired_configuration_targets t
                WHERE t.asset_id=c.artifact_id AND (t.version IS NULL OR t.version=c.artifact_version)));
        DELETE FROM environment_config_snapshots c WHERE c.artifact_kind IN ('skill','mcp','agent')
            AND (c.artifact_id LIKE 'self:%' OR EXISTS (SELECT 1 FROM retired_configuration_targets t
                WHERE t.asset_id=c.artifact_id AND (t.version IS NULL OR t.version=c.artifact_version)));
        DELETE FROM environment_config_values c WHERE c.artifact_kind IN ('skill','mcp','agent')
            AND (c.artifact_id LIKE 'self:%' OR EXISTS (SELECT 1 FROM retired_configuration_targets t
                WHERE t.asset_id=c.artifact_id AND t.version IS NULL));
    END IF;
    IF to_regclass('role_im_bots') IS NOT NULL THEN
        DELETE FROM role_im_outbox WHERE agent_asset_id IN (SELECT id FROM retired_marketplace_assets);
        DELETE FROM role_im_validations WHERE agent_asset_id IN (SELECT id FROM retired_marketplace_assets);
        DELETE FROM role_im_connections WHERE role_bot_id IN
            (SELECT id FROM role_im_bots WHERE agent_asset_id IN (SELECT id FROM retired_marketplace_assets));
        DELETE FROM role_im_credentials WHERE agent_asset_id IN (SELECT id FROM retired_marketplace_assets);
        DELETE FROM role_im_bots WHERE agent_asset_id IN (SELECT id FROM retired_marketplace_assets);
    END IF;
    IF to_regclass('im_bot_connections') IS NOT NULL THEN
        DELETE FROM im_bot_connections WHERE agent_asset_id IN (SELECT id FROM retired_marketplace_assets);
    END IF;
    DELETE FROM marketplace_asset_events WHERE asset_id IN (SELECT id FROM retired_marketplace_assets);
    DELETE FROM marketplace_asset_aliases WHERE scope='self' OR asset_id IN (SELECT id FROM retired_marketplace_assets);
    UPDATE marketplace_assets a
    SET latest_version=COALESCE((SELECT version FROM marketplace_asset_releases r
        WHERE r.asset_id=a.id AND r.scope=a.current_scope ORDER BY r.published_at DESC,r.id DESC LIMIT 1),''),
        revision=revision+1, tag_revision=tag_revision+1
    WHERE a.current_scope IN ('workspace','public') AND EXISTS (SELECT 1 FROM marketplace_asset_releases r
        WHERE r.asset_id=a.id AND r.version=a.latest_version AND r.scope='self');
    DELETE FROM marketplace_asset_releases WHERE scope='self' OR asset_id IN (SELECT id FROM retired_marketplace_assets);
    DELETE FROM marketplace_assets WHERE id IN (SELECT id FROM retired_marketplace_assets);

    ALTER TABLE marketplace_assets DROP CONSTRAINT IF EXISTS marketplace_assets_check,
        DROP CONSTRAINT IF EXISTS marketplace_assets_current_scope_check,
        ALTER COLUMN origin_workspace_id SET NOT NULL, ALTER COLUMN maintenance_workspace_id SET NOT NULL,
        ADD CONSTRAINT marketplace_assets_shared_scope_check CHECK (current_scope IN ('workspace','public'));
    ALTER TABLE marketplace_asset_releases DROP CONSTRAINT IF EXISTS marketplace_asset_releases_scope_check,
        DROP CONSTRAINT IF EXISTS marketplace_asset_releases_shared_workspace_check,
        ALTER COLUMN workspace_id SET NOT NULL,
        ADD CONSTRAINT marketplace_asset_releases_scope_check CHECK (scope IN ('workspace','public'));
    ALTER TABLE marketplace_asset_aliases DROP CONSTRAINT IF EXISTS marketplace_asset_aliases_scope_check,
        ADD CONSTRAINT marketplace_asset_aliases_scope_check CHECK (scope IN ('workspace','public'));
    DROP INDEX IF EXISTS marketplace_assets_personal_kind_name_unique;
    DROP INDEX IF EXISTS marketplace_assets_kind_name_unique;
    CREATE UNIQUE INDEX marketplace_assets_kind_name_unique ON marketplace_assets(kind,name) WHERE status <> 'deleted';
END
$$;
