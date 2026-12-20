package agentconversation

import (
	"context"
	"database/sql"
	"errors"
	"sync"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type forceProjectPurgeReservation interface {
	ForceReservePurge(context.Context, string, string) (func(), error)
}

// reservePurgeCommand 先核验删除身份，再取消目标 Thread/文件请求。
// 确认名或版本错误不终止任何工作；核验与意图提交间仍会再次 CAS，等待时不持有 SQLite。
func (s *Store) reservePurgeCommand(ctx context.Context, q api.Request, input api.ProjectPurgeRequest, fingerprint string) (func(), error) {
	if err := s.validatePurgeReservation(ctx, q, input, fingerprint); err != nil {
		return nil, err
	}
	releaseThreads, err := s.threadTasks.quiesce(ctx, q.WorkspaceID, q.ProjectID)
	if err != nil {
		return nil, err
	}
	reserve := s.reserveProjectPurge
	if force, ok := s.purgeWorkspace.(forceProjectPurgeReservation); ok {
		reserve = force.ForceReservePurge
	}
	releaseFiles, err := reserve(ctx, q.WorkspaceID, q.ProjectID)
	if err != nil {
		releaseThreads()
		return nil, err
	}
	return sync.OnceFunc(func() { releaseFiles(); releaseThreads() }), nil
}

func (s *Store) validatePurgeReservation(ctx context.Context, q api.Request, input api.ProjectPurgeRequest, fingerprint string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var key, savedDigest string
	var body []byte
	err = tx.QueryRowContext(ctx, `SELECT key,digest,document FROM project_purges WHERE project=? AND workspace=?`, q.ProjectID, q.WorkspaceID).Scan(&key, &savedDigest, &body)
	if err == nil {
		_, err = decodePurgePlan(body, key, savedDigest, q.IdempotencyKey, fingerprint)
		return err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err = purgeCommandUnused(ctx, tx, q); err == nil {
		_, err = s.confirmPurgeProject(ctx, tx, q, input)
	}
	if err == nil {
		err = s.requirePurgeCapabilities()
	}
	if err == nil {
		if _, forced := s.purgeWorkspace.(forceProjectPurgeReservation); forced {
			// 强制停止前先验证纯安全边界；排空后会在意图事务中重新捕获目录身份。
			_, err = s.preparePurgePlan(ctx, tx, q, input)
		}
	}
	if err != nil {
		return rollbackUnstartedPurge(tx, err)
	}
	return nil
}

func purgeStartResult(result api.ProjectPurgeResult, err error) (api.ProjectPurgeResult, error) {
	if refused, ok := errors.AsType[*purgeNotStartedError](err); ok {
		result.NotStarted = true
		result.Reason = purgeRefusalReason(refused.cause)
		return result, nil
	}
	return result, err
}
