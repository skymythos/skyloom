package diagnosticexecution

import (
	"context"
	"errors"
	"time"
)

// ClaimPending 使用行锁跳过其他实例持有的任务，过期租约可恢复，永远不租用 accepted 源码。
func (r *PostgresRepository) ClaimPending(ctx context.Context, token string, now, until time.Time, limit int) ([]Receipt, error) {
	rows, err := r.pool.Query(ctx, `WITH candidates AS (
 SELECT id FROM sandbox_diagnostic_receipts
 WHERE phase='terminal' AND ready AND state<>'revoked' AND expires_at>$2
 AND (learning_state='pending' OR (learning_state='leased' AND lease_until<=$2))
 ORDER BY created_at,id LIMIT $4 FOR UPDATE SKIP LOCKED
 ) UPDATE sandbox_diagnostic_receipts AS receipt
 SET learning_state='leased',lease_token=$1,lease_until=$3 FROM candidates
 WHERE receipt.id=candidates.id
 RETURNING receipt.id,receipt.scope,receipt.execution_id,receipt.phase,receipt.digest,receipt.body_ref,receipt.state,receipt.ready,
 receipt.created_at,receipt.expires_at,receipt.learning_state,receipt.lease_token,receipt.lease_until`, token, now, until, limit)
	if err != nil {
		return nil, err
	}
	return collectReceipts(rows)
}

// FinishLearning 对令牌、期限、状态执行 CAS，撤权或过期后旧消费者不能提交。
func (r *PostgresRepository) FinishLearning(ctx context.Context, id, token string, now time.Time, state string) error {
	result, err := r.pool.Exec(ctx, `UPDATE sandbox_diagnostic_receipts
 SET learning_state=$4,lease_token='',lease_until=NULL
 WHERE id=$1 AND lease_token=$2 AND learning_state='leased' AND lease_until>$3 AND expires_at>$3 AND state<>'revoked'`, id, token, now, state)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	return nil
}

// Expired 同时返回已撤销记录，让治理任务重试对象删除。
func (r *PostgresRepository) Expired(ctx context.Context, now time.Time, limit int) ([]Receipt, error) {
	rows, err := r.pool.Query(ctx, "SELECT "+columns+` FROM sandbox_diagnostic_receipts WHERE expires_at<=$1 OR state='revoked' ORDER BY expires_at,id LIMIT $2`, now, limit)
	if err != nil {
		return nil, err
	}
	return collectReceipts(rows)
}

// Delete 保留撤权墓碑直到有限保留期限结束，避免在途上传失去治理引用。
func (r *PostgresRepository) Delete(ctx context.Context, id string) error {
	_, err := r.pool.Exec(ctx, `DELETE FROM sandbox_diagnostic_receipts WHERE id=$1 AND expires_at<=CURRENT_TIMESTAMP - interval '1 minute'`, id)
	return err
}

// MarkReady 在正文上传完成后发布回执，撤权与过期记录不能被重新激活。
func (r *PostgresRepository) MarkReady(ctx context.Context, id, digest string, now time.Time) (Receipt, error) {
	value, err := scanReceipt(r.pool.QueryRow(ctx, `UPDATE sandbox_diagnostic_receipts SET ready=true
 WHERE id=$1 AND digest=$2 AND state<>'revoked' AND expires_at>$3 RETURNING `+columns, id, digest, now))
	if errors.Is(err, ErrNotFound) {
		return Receipt{}, ErrDenied
	}
	return value, err
}

// Revoke 使学习租约立即失效，正文在独立治理入口清除。
func (r *PostgresRepository) Revoke(ctx context.Context, scope Scope) error {
	_, err := r.pool.Exec(ctx, `UPDATE sandbox_diagnostic_receipts SET state='revoked',learning_state='skipped',lease_token='',lease_until=NULL WHERE scope_digest=$1`, scopeDigest(scope))
	return err
}
