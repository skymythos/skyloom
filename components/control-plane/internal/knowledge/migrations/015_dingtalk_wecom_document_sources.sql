-- 扩展 documents_source_kind_check 以支持钉钉与企业微信文档同步来源；保留现有文档及其他约束，可重复执行。
DO $$
BEGIN
    ALTER TABLE knowledge_control.documents
        DROP CONSTRAINT IF EXISTS documents_source_kind_check;
    ALTER TABLE knowledge_control.documents
        ADD CONSTRAINT documents_source_kind_check
        CHECK (source_kind IN ('unknown', 'manual', 'upload', 'lark', 'slack', 'feishu', 'dingtalk', 'wecom', 'github_wiki', 'api'));
END $$;
