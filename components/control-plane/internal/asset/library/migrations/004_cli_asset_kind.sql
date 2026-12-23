-- 资产类型约束的唯一定义。新增类型时修改这里，不要在更早的迁移中重建约束。
ALTER TABLE marketplace_assets
    DROP CONSTRAINT IF EXISTS marketplace_assets_kind_check;
ALTER TABLE marketplace_assets
    ADD CONSTRAINT marketplace_assets_kind_check
    CHECK (kind IN ('flow','worknode','skill','mcp','agent','cli'));

ALTER TABLE marketplace_asset_aliases
    DROP CONSTRAINT IF EXISTS marketplace_asset_aliases_kind_check;
ALTER TABLE marketplace_asset_aliases
    ADD CONSTRAINT marketplace_asset_aliases_kind_check
    CHECK (kind IN ('flow','worknode','skill','mcp','agent','cli'));
