-- 名称是资产唯一键与能力检索键，只能由创建写入。改名会让别名、目录检索和既有引用按旧名失配，
-- 因此在这里按行兜底：更新可以重复写回同一名称，但不能改变它。
CREATE OR REPLACE FUNCTION marketplace_assets_reject_rename() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.name IS DISTINCT FROM OLD.name THEN
        RAISE EXCEPTION 'marketplace asset name is immutable' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END
$$;

DROP TRIGGER IF EXISTS marketplace_assets_name_immutable ON marketplace_assets;
CREATE TRIGGER marketplace_assets_name_immutable BEFORE UPDATE OF name ON marketplace_assets
    FOR EACH ROW EXECUTE FUNCTION marketplace_assets_reject_rename();
