package documentsync

import "context"

func (r *PostgresRepository) ListRecentRuns(ctx context.Context, rootID string, limit int) ([]SyncRun, error) {
	if limit < 1 || limit > 1000 {
		return nil, ErrInvalid
	}
	return r.readRuns(ctx, `SELECT id,root_id,status,cursor_before,cursor_after,checkpoint_before,checkpoint_after,full_scan,failure,started_at,finished_at FROM document_sync_runs WHERE root_id=$1 ORDER BY started_at DESC,id DESC LIMIT $2`, rootID, limit)
}
