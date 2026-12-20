DO $$
BEGIN
    IF to_regclass('knowledge_control.platform_models') IS NOT NULL THEN
        UPDATE knowledge_control.platform_models AS platform_model
        SET gateway_model = entry.value->>'modelId'
        FROM llm_gateways AS gateway
        CROSS JOIN LATERAL jsonb_each(gateway.models::jsonb) AS entry
        WHERE gateway.kind = 'embedding'
          AND platform_model.type = 'embedding'
          AND platform_model.gateway_id = gateway.id
          AND platform_model.gateway_model = entry.key
          AND entry.value->>'modelId' IS NOT NULL;
    END IF;
END $$;

UPDATE llm_gateways AS gateway
SET models = canonical.models
FROM (
    SELECT id, jsonb_object_agg(entry.value->>'modelId', entry.value) AS models
    FROM llm_gateways
    CROSS JOIN LATERAL jsonb_each(models::jsonb) AS entry
    WHERE kind = 'embedding'
    GROUP BY id
) AS canonical
WHERE gateway.id = canonical.id
  AND gateway.kind = 'embedding'
  AND gateway.models::jsonb IS DISTINCT FROM canonical.models;
