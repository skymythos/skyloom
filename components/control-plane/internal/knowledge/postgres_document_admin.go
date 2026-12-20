package knowledge

import "context"

// SetDocumentSourceBytes 仅回填同一原文快照的未知大小，不改变业务版本与更新时间。
func (r *PostgresRepository) SetDocumentSourceBytes(ctx context.Context, document Document, size int64) error {
	if size < 0 {
		return ErrInvalid
	}
	_, err := r.pool.Exec(ctx, `UPDATE knowledge_control.documents SET draft_source_bytes=$5 WHERE id=$1 AND draft_revision=$2 AND draft_sha256=$3 AND draft_object_key=$4 AND draft_source_bytes IS NULL`, document.ID, document.DraftRevision, document.DraftSource.SHA256, document.DraftSource.ObjectKey, size)
	return err
}

// ListCurrentDocumentRevisions 一次读取活跃文章当前发布和待处理的版本，不扫描历史版本。
func (r *PostgresRepository) ListCurrentDocumentRevisions(ctx context.Context, knowledgeBaseID string) (map[string]DocumentRevision, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+documentRevisionColumns+` FROM knowledge_control.document_revisions WHERE id IN (SELECT unnest(ARRAY[published_revision_id,pending_published_revision_id]) FROM knowledge_control.documents WHERE knowledge_base_id=$1 AND archived_at IS NULL)`, knowledgeBaseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := map[string]DocumentRevision{}
	for rows.Next() {
		value, scanErr := scanDocumentRevision(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values[value.ID] = value
	}
	return values, rows.Err()
}
