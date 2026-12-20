package state

import (
	"context"
	"errors"
)

// ConsumeWorkspaceSource 在此根的首次可信来源消费时持久保存关联。
// 唯一行永不自动清除；即使原writer正常退出，重启也不能凭空库/旧source重新变fresh。
func (s *Store) ConsumeWorkspaceSource(ctx context.Context, identity string) error {
	if identity == "" {
		return errors.New("workspace source identity is required")
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO workspace_runtime_source(singleton,identity) VALUES(1,?)`, identity)
	return err
}
