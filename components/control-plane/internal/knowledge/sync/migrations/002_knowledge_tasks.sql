ALTER TABLE document_sync_documents ADD COLUMN IF NOT EXISTS content_type text NOT NULL DEFAULT '';
ALTER TABLE document_sync_roots ADD COLUMN IF NOT EXISTS task_config jsonb;
ALTER TABLE document_sync_documents ADD COLUMN IF NOT EXISTS target_scope text NOT NULL DEFAULT '';
UPDATE document_sync_documents SET target_scope=project_id WHERE target_scope='';
ALTER TABLE document_sync_documents DROP CONSTRAINT IF EXISTS document_sync_documents_connection_id_project_id_external_doc_key;
DO $$
DECLARE item record;
BEGIN
    FOR item IN SELECT conname FROM pg_constraint WHERE conrelid='document_sync_documents'::regclass AND contype='u' AND pg_get_constraintdef(oid)='UNIQUE (connection_id, project_id, external_document_id)'
    LOOP EXECUTE format('ALTER TABLE document_sync_documents DROP CONSTRAINT %I',item.conname); END LOOP;
END $$;
CREATE UNIQUE INDEX IF NOT EXISTS document_sync_documents_scope_identity
    ON document_sync_documents(connection_id,target_scope,external_document_id);
CREATE TABLE IF NOT EXISTS document_sync_capabilities (
    connector_id text PRIMARY KEY,
    document_sync_enabled boolean NOT NULL DEFAULT false,
    revision bigint NOT NULL CHECK(revision>0)
);

-- 旧根保留原项目和内容，必须由管理员重新确认个人授权与目标知识库。
UPDATE document_sync_roots
SET paused=true,
    task_config=jsonb_build_object(
        'name','旧文档同步','sourceType',provider,
        'connectorId',CASE WHEN provider IN ('feishu','lark') THEN 'enterprise-'||provider ELSE '' END,
        'ownerUserId','','knowledgeBaseId','','folderPath','',
        'selection',jsonb_build_object('include',jsonb_build_array(external_root_id),'exclude','[]'::jsonb),
        'frequency','manual','migrationRequired',true,'legacyProjectId',project_id),
    revision=revision+1
WHERE task_config IS NULL;
DO $$
DECLARE item record;
BEGIN
    FOR item IN SELECT conname FROM pg_constraint WHERE conrelid='document_sync_roots'::regclass AND contype='u' AND pg_get_constraintdef(oid)='UNIQUE (connection_id, project_id, external_root_id)'
    LOOP EXECUTE format('ALTER TABLE document_sync_roots DROP CONSTRAINT %I',item.conname); END LOOP;
END $$;
CREATE UNIQUE INDEX IF NOT EXISTS document_sync_roots_legacy_identity
    ON document_sync_roots(connection_id,project_id,external_root_id) WHERE task_config IS NULL;
ALTER TABLE document_sync_runs DROP CONSTRAINT IF EXISTS document_sync_runs_status_check;
ALTER TABLE document_sync_runs ADD CONSTRAINT document_sync_runs_status_check
    CHECK(status IN ('running','succeeded','partial','failed','authorization_failed','stopped'));
