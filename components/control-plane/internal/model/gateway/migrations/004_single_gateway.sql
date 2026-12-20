ALTER TABLE llm_gateways
    ADD COLUMN IF NOT EXISTS singleton boolean DEFAULT true;

-- Older installations can contain several gateways. Preserve those rows and
-- their credentials, but expose exactly one active gateway under the new
-- singleton contract. Prefer the gateway selected for platform agents; when
-- there is no selection, retain the most recently updated gateway.
UPDATE llm_gateways
SET singleton = NULL
WHERE to_regclass('public.llm_gateways_singleton_unique') IS NULL
  AND NOT EXISTS (
      SELECT 1
      FROM information_schema.columns
      WHERE table_schema = current_schema()
        AND table_name = 'llm_gateways'
        AND column_name = 'kind'
  );

WITH active_gateway AS (
    SELECT gateway.id
    FROM llm_gateways AS gateway
    LEFT JOIN platform_agent_model_selection AS selection
        ON selection.gateway_id = gateway.id
    ORDER BY (selection.gateway_id IS NOT NULL) DESC, gateway.updated_at DESC, gateway.id
    LIMIT 1
)
UPDATE llm_gateways AS gateway
SET singleton = true
FROM active_gateway
WHERE to_regclass('public.llm_gateways_singleton_unique') IS NULL
  AND NOT EXISTS (
      SELECT 1
      FROM information_schema.columns
      WHERE table_schema = current_schema()
        AND table_name = 'llm_gateways'
        AND column_name = 'kind'
  )
  AND gateway.id = active_gateway.id;

DO $$
BEGIN
    -- Newer schemas allow one singleton per gateway kind. Migrations are
    -- intentionally replayable on every startup, so do not recreate the
    -- superseded global singleton index after migration 006 added `kind`.
    IF NOT EXISTS (
        SELECT 1
        FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND table_name = 'llm_gateways'
          AND column_name = 'kind'
    ) THEN
        CREATE UNIQUE INDEX IF NOT EXISTS llm_gateways_singleton_unique
            ON llm_gateways(singleton)
            WHERE singleton IS TRUE;
    END IF;
END $$;
