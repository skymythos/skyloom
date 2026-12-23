ALTER TABLE llm_gateways ADD COLUMN IF NOT EXISTS deleted_at timestamptz;

-- 保留网关行及所有历史外键；墓碑只从活动目录隐藏，不能重新绑定或激活凭据。
CREATE OR REPLACE FUNCTION reject_deleted_llm_gateway_binding() RETURNS trigger AS $$
DECLARE archived_at timestamptz;
BEGIN
    SELECT deleted_at INTO archived_at FROM llm_gateways WHERE id=NEW.gateway_id FOR KEY SHARE;
    IF archived_at IS NOT NULL THEN
        RAISE EXCEPTION 'LLM gateway is deleted' USING ERRCODE='23503';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS active_gateway_required ON user_llm_credentials;
CREATE TRIGGER active_gateway_required BEFORE INSERT OR UPDATE ON user_llm_credentials
    FOR EACH ROW WHEN (NEW.configured) EXECUTE FUNCTION reject_deleted_llm_gateway_binding();
DROP TRIGGER IF EXISTS active_gateway_required ON platform_llm_credentials;
CREATE TRIGGER active_gateway_required BEFORE INSERT OR UPDATE ON platform_llm_credentials
    FOR EACH ROW WHEN (NEW.configured) EXECUTE FUNCTION reject_deleted_llm_gateway_binding();
DROP TRIGGER IF EXISTS active_gateway_required ON workspace_llm_credentials;
CREATE TRIGGER active_gateway_required BEFORE INSERT OR UPDATE ON workspace_llm_credentials
    FOR EACH ROW WHEN (NEW.configured) EXECUTE FUNCTION reject_deleted_llm_gateway_binding();
DROP TRIGGER IF EXISTS active_gateway_required ON platform_agent_model_selection;
CREATE TRIGGER active_gateway_required BEFORE INSERT OR UPDATE ON platform_agent_model_selection
    FOR EACH ROW EXECUTE FUNCTION reject_deleted_llm_gateway_binding();
DROP TRIGGER IF EXISTS active_gateway_required ON platform_developer_agent_cli_profiles;
CREATE TRIGGER active_gateway_required BEFORE INSERT OR UPDATE ON platform_developer_agent_cli_profiles
    FOR EACH ROW WHEN (NEW.enabled) EXECUTE FUNCTION reject_deleted_llm_gateway_binding();
