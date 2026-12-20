\set ON_ERROR_STOP on
\getenv runtime_image FUSION_TARGET_RUNTIME_IMAGE
\getenv development_image FUSION_TARGET_DEVELOPMENT_IMAGE
\getenv previous_runtime FUSION_PREVIOUS_RUNTIME_IMAGE
\getenv previous_development FUSION_PREVIOUS_DEVELOPMENT_IMAGE
\getenv installation_id FUSION_INSTALLATION_ID

BEGIN;
SET LOCAL lock_timeout = '30s';
SET LOCAL statement_timeout = '60s';
CREATE TABLE IF NOT EXISTS sandbox_runtime_deployment_images (
    installation_id text NOT NULL,
    purpose text NOT NULL CHECK (purpose IN ('runtime', 'development')),
    image text NOT NULL,
    PRIMARY KEY (installation_id, purpose)
);
CREATE TEMP TABLE deployment_image_input (purpose text PRIMARY KEY, target text, previous text) ON COMMIT DROP;
INSERT INTO deployment_image_input VALUES
    ('runtime', :'runtime_image', :'previous_runtime'),
    ('development', :'development_image', :'previous_development');
CREATE TEMP TABLE deployment_identity (id text) ON COMMIT DROP;
INSERT INTO deployment_identity VALUES (:'installation_id');

CREATE FUNCTION pg_temp.replace_deployment_images(document jsonb, replacements jsonb) RETURNS jsonb
LANGUAGE plpgsql AS $$
DECLARE
    result jsonb;
    item record;
BEGIN
    IF jsonb_typeof(document) = 'object' THEN
        result := '{}'::jsonb;
        FOR item IN SELECT * FROM jsonb_each(document) LOOP
            IF item.key = 'image' AND jsonb_typeof(item.value) = 'string' AND replacements ? (item.value #>> '{}') THEN
                result := result || jsonb_build_object(item.key, replacements->(item.value #>> '{}'));
            ELSE
                result := result || jsonb_build_object(item.key, pg_temp.replace_deployment_images(item.value, replacements));
            END IF;
        END LOOP;
        RETURN result;
    ELSIF jsonb_typeof(document) = 'array' THEN
        SELECT COALESCE(jsonb_agg(pg_temp.replace_deployment_images(value, replacements) ORDER BY ordinal), '[]'::jsonb)
            INTO result FROM jsonb_array_elements(document) WITH ORDINALITY AS items(value, ordinal);
        RETURN result;
    END IF;
    RETURN document;
END $$;
CREATE TEMP TABLE deployment_image_mapping (previous text PRIMARY KEY, target text) ON COMMIT DROP;

-- 目录行锁与管理员 CAS 保存共用提交边界；并发修改不能被旧快照覆盖。
SELECT id FROM sandbox_runtime_catalog WHERE id = 1 FOR UPDATE;
DO $$
DECLARE
    source jsonb;
    updated jsonb;
    baseline text;
    item record;
    mapping jsonb := '{}'::jsonb;
BEGIN
    SELECT configuration INTO STRICT source FROM sandbox_runtime_catalog WHERE id = 1;
    IF (SELECT id FROM deployment_identity) = '' THEN
        RAISE EXCEPTION 'runtime catalog sync requires installation identity';
    END IF;
    IF EXISTS (SELECT FROM sandbox_runtime_deployment_images WHERE installation_id <> (SELECT id FROM deployment_identity)) THEN
        RAISE EXCEPTION 'runtime catalog belongs to a different installation';
    END IF;
    FOR item IN SELECT * FROM deployment_image_input ORDER BY purpose LOOP
        IF item.target !~ '^\S+@sha256:[a-f0-9]{64}$' OR
           (item.previous <> '' AND item.previous !~ '^\S+@sha256:[a-f0-9]{64}$') THEN
            RAISE EXCEPTION 'runtime catalog sync requires digest-pinned images for %', item.purpose;
        END IF;
        SELECT image INTO baseline FROM sandbox_runtime_deployment_images
            WHERE installation_id = (SELECT id FROM deployment_identity) AND purpose = item.purpose;
        baseline := COALESCE(baseline, NULLIF(item.previous, ''), item.target);
        IF mapping ? baseline AND mapping->>baseline <> item.target THEN
            RAISE EXCEPTION 'shared runtime/development image has different targets; split catalog references before deployment';
        END IF;
        mapping := mapping || jsonb_build_object(baseline, item.target);
    END LOOP;

    -- 首次接管旧安装必须有可信旧值；不能把遗漏的旧目录误认成管理员定制后报告成功。
    IF NOT EXISTS (SELECT FROM sandbox_runtime_deployment_images WHERE installation_id = (SELECT id FROM deployment_identity)) THEN
        FOR item IN SELECT * FROM deployment_image_input LOOP
            IF item.purpose = 'development' THEN
                SELECT value->>'image' INTO baseline FROM jsonb_array_elements(source#>'{development,images}')
                    WHERE value->>'id' = source#>>'{development,defaultImageId}';
                IF source->'images' IS NOT NULL AND source->'images' <> 'null'::jsonb THEN
                    SELECT value->>'image' INTO baseline FROM jsonb_array_elements(source->'images')
                        WHERE value->>'id' = source#>>'{development,defaultImageId}';
                END IF;
            ELSE
                baseline := source#>>'{workflow,image}';
            END IF;
            IF item.previous IN ('', item.target) AND baseline IS DISTINCT FROM item.target THEN
                RAISE EXCEPTION 'legacy % catalog has no trusted previous image; set runtimeCatalogSync.previousImages before adoption', item.purpose;
            END IF;
        END LOOP;
    END IF;

    INSERT INTO deployment_image_mapping SELECT * FROM jsonb_each_text(mapping);
    SELECT pg_temp.replace_deployment_images(source, mapping) INTO updated;
    IF jsonb_typeof(updated->'images') = 'array' AND EXISTS (
        SELECT value->>'image' FROM jsonb_array_elements(updated->'images')
        GROUP BY value->>'image' HAVING count(*) > 1
    ) THEN
        RAISE EXCEPTION 'runtime catalog targets would duplicate directory image addresses; merge references before deployment';
    END IF;
    IF updated IS DISTINCT FROM source THEN
        UPDATE sandbox_runtime_catalog SET configuration = updated, revision = revision + 1,
            updated_by = 'deployment/runtime-catalog-sync', updated_at = clock_timestamp() WHERE id = 1;
        RAISE NOTICE 'runtime catalog images synchronized';
    ELSE
        RAISE NOTICE 'runtime catalog unchanged; custom image references retained';
    END IF;
    INSERT INTO sandbox_runtime_deployment_images
        SELECT (SELECT id FROM deployment_identity), purpose, target FROM deployment_image_input
        ON CONFLICT (installation_id, purpose) DO UPDATE SET image = EXCLUDED.image;
END $$;

-- 回读受管引用：事务提交前必须证明没有仍引用已替换镜像的目录项。
DO $$
DECLARE
    entry record;
BEGIN
    FOR entry IN SELECT * FROM deployment_image_mapping WHERE previous <> target LOOP
        IF NOT EXISTS (SELECT FROM deployment_image_input WHERE target = entry.previous) AND
            jsonb_path_exists((SELECT configuration FROM sandbox_runtime_catalog WHERE id = 1),
                '$.**.image ? (@ == $old)', jsonb_build_object('old', entry.previous)) THEN
            RAISE EXCEPTION 'runtime catalog still references previous image';
        END IF;
    END LOOP;
END $$;
COMMIT;
SELECT revision AS catalog_revision FROM sandbox_runtime_catalog WHERE id = 1;
