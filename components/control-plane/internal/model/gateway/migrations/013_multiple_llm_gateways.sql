ALTER TABLE llm_gateways ADD COLUMN IF NOT EXISTS enabled boolean NOT NULL DEFAULT true;
DROP INDEX IF EXISTS llm_gateways_source_singleton_unique;
CREATE UNIQUE INDEX IF NOT EXISTS llm_gateways_embedding_source_unique
    ON llm_gateways(kind,source) WHERE kind='embedding' AND singleton IS TRUE;

-- 旧单例升级隐藏的 LLM 行及凭据保留，重新进入管理目录时保持禁用，避免意外恢复调用。
UPDATE llm_gateways SET enabled=false WHERE kind='llm' AND singleton IS NOT TRUE;
UPDATE llm_gateways SET singleton=true WHERE kind='llm' AND singleton IS NOT TRUE;
