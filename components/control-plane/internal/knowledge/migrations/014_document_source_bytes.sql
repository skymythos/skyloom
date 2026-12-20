-- NULL 表示升级前未统计；零字节原文保留为 0。重复迁移不改写已有数据。
ALTER TABLE knowledge_control.documents
    ADD COLUMN IF NOT EXISTS draft_source_bytes bigint
    CHECK (draft_source_bytes >= 0);
