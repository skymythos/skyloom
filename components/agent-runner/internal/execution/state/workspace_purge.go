package state

import "context"

// PurgeWorkspaceRecords 只删除已获得文件准入隔离的规范目录对应编辑回执与资源记录。
func (s *Store) PurgeWorkspaceRecords(ctx context.Context, paths []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, path := range paths {
		if _, err = tx.ExecContext(ctx, `DELETE FROM workspace_file_receipts WHERE resource IN(SELECT id FROM workspace_edit_resources WHERE path=?)`, path); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM workspace_edit_resources WHERE path=?`, path); err != nil {
			return err
		}
	}
	return tx.Commit()
}
