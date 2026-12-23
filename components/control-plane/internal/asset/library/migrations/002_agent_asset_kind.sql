-- 每次启动都会重放全部迁移，所以这里只改写旧数据；类型约束只在最后一个类型迁移（004）中定义。
ALTER TABLE marketplace_assets
    DROP CONSTRAINT IF EXISTS marketplace_assets_kind_check;
UPDATE marketplace_assets SET kind='worknode' WHERE kind='stage';

ALTER TABLE marketplace_asset_aliases
    DROP CONSTRAINT IF EXISTS marketplace_asset_aliases_kind_check;
UPDATE marketplace_asset_aliases SET kind='worknode' WHERE kind='stage';
