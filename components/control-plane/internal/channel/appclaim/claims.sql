CREATE TABLE IF NOT EXISTS im_application_claims (
    provider_family text NOT NULL CHECK (provider_family IN ('lark', 'slack', 'wecom', 'dingtalk')),
    app_id text NOT NULL CHECK (app_id <> ''),
    connection_table text NOT NULL CHECK (connection_table IN ('im_bot_connections', 'role_im_connections', 'autopilot_im_connections', 'enterprise_connector_provider_configs')),
    connection_id text NOT NULL,
    CONSTRAINT im_application_claims_pkey PRIMARY KEY (provider_family, app_id),
    UNIQUE (connection_table, connection_id)
);

-- CREATE TABLE IF NOT EXISTS 不更新存量数据库的约束。
ALTER TABLE im_application_claims DROP CONSTRAINT IF EXISTS im_application_claims_provider_family_check;
ALTER TABLE im_application_claims ADD CONSTRAINT im_application_claims_provider_family_check
    CHECK (provider_family IN ('lark', 'slack', 'wecom', 'dingtalk'));
ALTER TABLE im_application_claims DROP CONSTRAINT IF EXISTS im_application_claims_connection_table_check;
ALTER TABLE im_application_claims ADD CONSTRAINT im_application_claims_connection_table_check
    CHECK (connection_table IN ('im_bot_connections', 'role_im_connections', 'autopilot_im_connections', 'enterprise_connector_provider_configs'));

CREATE OR REPLACE FUNCTION fusion_claim_im_application(source_table text, source_id text, provider text, app text, active boolean)
RETURNS void LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE family text;
BEGIN
    family := CASE lower(btrim(provider)) WHEN 'feishu' THEN 'lark' ELSE lower(btrim(provider)) END;
    app := btrim(app);
    -- 先释放本连接的旧键；若后续抢占失败，整笔连接写入一起回滚。
    DELETE FROM im_application_claims
        WHERE connection_table = source_table AND connection_id = source_id
        AND (NOT active OR provider_family <> family OR app_id <> app);
    IF NOT active THEN RETURN; END IF;
    INSERT INTO im_application_claims AS existing (provider_family, app_id, connection_table, connection_id)
        VALUES (family, app, source_table, source_id)
        ON CONFLICT (provider_family, app_id) DO UPDATE SET connection_id = EXCLUDED.connection_id
        WHERE existing.connection_table = EXCLUDED.connection_table AND existing.connection_id = EXCLUDED.connection_id;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'external IM application is already claimed'
            USING ERRCODE = '23505', CONSTRAINT = 'im_application_claims_pkey';
    END IF;
END;
$$;

CREATE OR REPLACE FUNCTION fusion_im_application_claim_trigger()
RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE provider text; active boolean;
BEGIN
    IF TG_OP = 'DELETE' THEN
        DELETE FROM im_application_claims WHERE connection_table = TG_TABLE_NAME AND connection_id = OLD.id::text;
        RETURN OLD;
    END IF;
    IF TG_TABLE_NAME = 'im_bot_connections' THEN
        provider := to_jsonb(NEW)->>'provider';
        active := true;
    ELSIF TG_TABLE_NAME = 'role_im_connections' THEN
        provider := to_jsonb(NEW)->>'provider_family';
        active := (to_jsonb(NEW)->>'management_state') <> 'revoked';
    ELSIF TG_TABLE_NAME = 'autopilot_im_connections' THEN
        provider := to_jsonb(NEW)->>'provider_family';
        active := (to_jsonb(NEW)->>'revoked_at') IS NULL;
    ELSE
        RAISE EXCEPTION 'unsupported IM connection table';
    END IF;
    PERFORM fusion_claim_im_application(TG_TABLE_NAME, NEW.id::text, provider, NEW.app_id, active);
    RETURN NEW;
END;
$$;

CREATE OR REPLACE FUNCTION fusion_claim_enterprise_connector_im_app()
RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE provider_id text; claim_id text; active boolean;
BEGIN
    IF TG_OP = 'DELETE' THEN
        DELETE FROM im_application_claims
        WHERE connection_table = 'enterprise_connector_provider_configs'
          AND connection_id = OLD.organization_id::text || ':' || OLD.id;
        RETURN OLD;
    END IF;
    provider_id := lower(btrim(NEW.id));
    IF provider_id NOT IN ('lark', 'feishu', 'slack', 'wecom', 'dingtalk') THEN
        RETURN NEW;
    END IF;
    claim_id := NEW.organization_id::text || ':' || NEW.id;
    active := btrim(NEW.app_id) <> '' AND (NEW.message_enabled OR NEW.login_enabled OR NEW.content_enabled OR NEW.lark_cli_enabled);
    PERFORM fusion_claim_im_application('enterprise_connector_provider_configs', claim_id, provider_id, NEW.app_id, active);
    RETURN NEW;
END;
$$;
