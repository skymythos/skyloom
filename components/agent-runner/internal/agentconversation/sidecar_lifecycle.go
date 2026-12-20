package agentconversation

import (
	"context"
	"database/sql"
	"errors"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// ConfigureSidecarLifecycle 在开放请求前绑定父级停止操作，并恢复已归档或删除会话的附属清理。
// 父级持久状态就是恢复依据；停止失败不会撤销归档，重试或重启继续收敛。
func (s *Store) ConfigureSidecarLifecycle(ctx context.Context, stop func(context.Context, string, string) error) error {
	if stop == nil {
		return ErrInvalid
	}
	s.stopSidecars = stop
	return s.stopClosedSidecars(ctx, "", "", "")
}

// AuthorizeExecution 拒绝已删除、归档或正在清理父级的新执行，历史读取仍使用 Binding。
func (s *Store) AuthorizeExecution(ctx context.Context, workspace, conversation string) error {
	c, err := s.Binding(ctx, workspace, conversation)
	if err != nil {
		return err
	}
	if c.ProjectID != "" {
		_, err = s.project(ctx, s.db, workspace, c.ProjectID, false)
	}
	return err
}

// mutateProjectWithSidecars 在父级事务提交后收敛附属执行，幂等重放也执行尚未完成的停止。
func (s *Store) mutateProjectWithSidecars(ctx context.Context, tx *sql.Tx, q api.Request) (any, error) {
	var value api.Project
	var err error
	if q.Operation == "project.update" {
		value, err = s.updateProject(ctx, tx, q)
	} else {
		value, err = s.archiveProject(ctx, tx, q)
	}
	if err != nil {
		return value, err
	}
	// 原命令重放不提交事务，先释放读事务再等待子请求退出。
	if err = tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		return value, err
	}
	return value, s.stopClosedSidecars(ctx, q.WorkspaceID, q.ProjectID, "")
}

// Delete 将附属 Sidecar 随会话删除；已提交但停止失败的请求可按同一会话重试。
func (s *Store) Delete(ctx context.Context, workspace, conversation string) error {
	var deleted bool
	err := s.db.QueryRowContext(ctx, `SELECT deleted FROM conversations WHERE workspace=? AND id=?`, workspace, conversation).Scan(&deleted)
	if err != nil || !deleted {
		if err = s.deleteConversation(ctx, workspace, conversation); err != nil {
			return err
		}
	}
	return s.stopClosedSidecars(ctx, workspace, "", conversation)
}

func (s *Store) stopClosedSidecars(ctx context.Context, workspace, project, conversation string) error {
	if s.stopSidecars == nil {
		return nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT c.workspace,c.id FROM conversations c LEFT JOIN projects p ON p.id=json_extract(c.document,'$.projectId') AND p.workspace=c.workspace WHERE (c.deleted=1 OR p.archived=1 OR COALESCE(json_extract(c.document,'$.archived'),0)=1) AND (?='' OR c.workspace=?) AND (?='' OR p.id=?) AND (?='' OR c.id=?)`, workspace, workspace, project, project, conversation, conversation)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	type scope struct{ workspace, conversation string }
	var scopes []scope
	for rows.Next() {
		var v scope
		if err = rows.Scan(&v.workspace, &v.conversation); err != nil {
			break
		}
		scopes = append(scopes, v)
	}
	err = errors.Join(err, rows.Err(), rows.Close())
	if err != nil {
		return err
	}
	// 不持有 SQLite 游标等待子进程；正在退出的请求可能仍需访问同一数据库。
	for _, v := range scopes {
		if err = s.stopSidecars(ctx, v.workspace, v.conversation); err != nil {
			return err
		}
	}
	return nil
}
