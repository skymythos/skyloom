package agentconversation

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
)

const journalCheckpointUpsert = `INSERT INTO ` + journalStateTable + `(id,generation,applied,baseline) VALUES(1,?,?,?)
	ON CONFLICT(id) DO UPDATE SET generation=excluded.generation,applied=excluded.applied,baseline=excluded.baseline`

// CompactJournal 把当前投影写成新基线并原子替换权威日志。
// 先独占唯一 SQLite 连接，再取得 journal 提交锁，保持“连接 -> commitMu”的固定顺序，
// 避免与已持连接等 commitMu 的业务事务形成锁反转。baseline 与水位都在这条连接上完成，
// 水位更新直接走原始 driver，绕过 Rewriting 模式下的日志路由。
func (s *Store) CompactJournal(ctx context.Context) error {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	old, release, err := s.journal.beginRewrite()
	if err != nil {
		return err
	}
	released := false
	defer func() {
		if !released {
			release(old)
		}
	}()
	generation, err := newJournalID()
	if err != nil {
		return err
	}
	payloads, err := buildJournalBaseline(ctx, conn, conn, s.owner, generation)
	if err != nil {
		return err
	}
	positions, err := old.Rewrite(payloads)
	if err != nil {
		s.journal.fail(err)
		return errors.Join(ErrUnavailable, err)
	}
	applied := int64(-1)
	if len(positions) > 0 {
		applied, err = journalApplied(positions[len(positions)-1].Sequence)
		if err != nil {
			s.journal.fail(err)
			return err
		}
	}
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), journalFinishTimeout)
	defer cancel()
	if err = execJournalMaintenance(finishCtx, conn, journalCheckpointUpsert, generation, applied, applied); err != nil {
		s.journal.fail(err)
		return err
	}
	release(old)
	released = true
	return nil
}

// execJournalMaintenance 在保留连接上直接调用底层 driver，不经过 stateConn 的
// journaling 路由（Rewriting 期间再次 prepareCommit 会重入已持有的 commitMu）。
func execJournalMaintenance(ctx context.Context, conn *sql.Conn, query string, args ...any) error {
	return conn.Raw(func(raw any) error {
		state, ok := raw.(*stateConn)
		if !ok {
			return fmt.Errorf("%w: unexpected driver connection %T", ErrUnavailable, raw)
		}
		ex, ok := state.Conn.(driver.ExecerContext)
		if !ok {
			return fmt.Errorf("%w: driver does not support maintenance exec", ErrUnavailable)
		}
		values := make([]driver.NamedValue, len(args))
		for i, arg := range args {
			values[i] = driver.NamedValue{Ordinal: i + 1, Value: arg}
		}
		_, err := ex.ExecContext(ctx, query, values)
		return err
	})
}
