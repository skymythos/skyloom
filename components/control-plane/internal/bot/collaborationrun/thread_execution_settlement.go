package collaborationrun

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
)

func (r *PostgresRepository) withThreadExecution(ctx context.Context, id string, fn func(pgx.Tx, ThreadExecution) error) error {
	return r.withTx(ctx, func(tx pgx.Tx) error {
		value, err := scanThreadExecution(tx.QueryRow(ctx, `SELECT `+threadExecutionColumns+` FROM collaboration_thread_executions WHERE id=$1`, id))
		if err != nil {
			return err
		}
		if _, err = getRoot(ctx, tx, value.RootID, " FOR UPDATE"); err != nil {
			return err
		}
		value, err = scanThreadExecution(tx.QueryRow(ctx, `SELECT `+threadExecutionColumns+` FROM collaboration_thread_executions WHERE id=$1 FOR UPDATE`, id))
		if err != nil {
			return err
		}
		return fn(tx, value)
	})
}

// MarkThreadExecution 保留取消义务；迟到的接受或网络失败不得覆盖取消或终态。
func (r *PostgresRepository) MarkThreadExecution(ctx context.Context, id string, revision int64, state ThreadExecutionState) (ThreadExecution, error) {
	if state != ThreadAccepted && state != ThreadUnknown {
		return ThreadExecution{}, ErrInvalid
	}
	var out ThreadExecution
	err := r.withThreadExecution(ctx, id, func(tx pgx.Tx, value ThreadExecution) error {
		out = value
		if value.State == ThreadTerminal || value.State == ThreadCancelRequested || value.State == state {
			return nil
		}
		if value.Revision != revision {
			return ErrConflict
		}
		var err error
		out, err = scanThreadExecution(tx.QueryRow(ctx, `UPDATE collaboration_thread_executions SET state=$2,revision=revision+1,updated_at=clock_timestamp() WHERE id=$1 AND revision=$3 RETURNING `+threadExecutionColumns, id, state, revision))
		return err
	})
	return out, err
}

// CompleteThreadExecution 仅接受调用方已核验的退出或未开始证明；终态与用量一起幂等落盘。
func (r *PostgresRepository) CompleteThreadExecution(ctx context.Context, id string, revision int64, status string, usage json.RawMessage) error {
	if !validThreadTerminal(status) || !json.Valid(usage) || len(usage) > 1<<20 {
		return ErrInvalid
	}
	return r.withThreadExecution(ctx, id, func(tx pgx.Tx, value ThreadExecution) error {
		if value.State == ThreadTerminal {
			return sameThreadTerminal(ctx, tx, value, status, usage)
		}
		if value.Revision != revision {
			return ErrConflict
		}
		if _, err := tx.Exec(ctx, `UPDATE collaboration_thread_executions SET state='terminal',terminal_status=$2,raw_usage=$3,revision=revision+1,updated_at=clock_timestamp() WHERE id=$1 AND revision=$4`, id, status, []byte(usage), revision); err != nil {
			return err
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE collaboration_roots SET active_count=active_count-1,revision=revision+1,updated_at=$2 WHERE id=$1`, value.RootID, now); err != nil {
			return err
		}
		return finalizeIfDrained(ctx, tx, value.RootID, now)
	})
}

func validThreadTerminal(status string) bool {
	switch status {
	case "succeeded", "failed", "canceled", "never_started":
		return true
	default:
		return false
	}
}

func sameThreadTerminal(ctx context.Context, tx pgx.Tx, value ThreadExecution, status string, usage json.RawMessage) error {
	if value.TerminalStatus != status {
		return ErrIdempotencyConflict
	}
	var same bool
	if err := tx.QueryRow(ctx, `SELECT raw_usage=$2::jsonb FROM collaboration_thread_executions WHERE id=$1`, value.ID, []byte(usage)).Scan(&same); err != nil {
		return err
	}
	if !same {
		return ErrIdempotencyConflict
	}
	return nil
}

func requestThreadExecutionStops(ctx context.Context, tx pgx.Tx, root string) error {
	_, err := tx.Exec(ctx, `UPDATE collaboration_thread_executions SET state='cancel_requested',revision=revision+1,updated_at=clock_timestamp() WHERE root_id=$1 AND state NOT IN ('terminal','cancel_requested')`, root)
	return err
}
