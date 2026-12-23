package agentconversation

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/sessionjournal"
)

// journalNonWriteKeywords 是无需包事务的语句；事务性 DDL 仍会安全包入。
var journalNonWriteKeywords = map[string]bool{
	"": true, "PRAGMA": true, "VACUUM": true, "ATTACH": true, "DETACH": true,
	"ANALYZE": true, "REINDEX": true, "EXPLAIN": true, "BEGIN": true,
	"COMMIT": true, "ROLLBACK": true, "SAVEPOINT": true, "RELEASE": true,
}

// journalWriteStatement 决定 auto-commit Exec 是否需要包一层显式事务。
// 事务性 DDL 也可以安全包入；只排除不能在事务内执行或会破坏事务边界的语句。
func journalWriteStatement(query string) bool {
	return !journalNonWriteKeywords[firstSQLKeyword(query)]
}

// journalWriteQuery 只把 RETURNING 等写查询包入事务；普通 SELECT 不改变提交边界。
func journalWriteQuery(query string) bool {
	switch firstSQLKeyword(query) {
	case "INSERT", "UPDATE", "DELETE", "REPLACE", "WITH":
		return true
	default:
		return false
	}
}

func firstSQLKeyword(query string) string {
	query = strings.TrimSpace(query)
	for {
		if strings.HasPrefix(query, "--") {
			if index := strings.IndexByte(query, '\n'); index >= 0 {
				query = strings.TrimSpace(query[index+1:])
				continue
			}
			return ""
		}
		if strings.HasPrefix(query, "/*") {
			if index := strings.Index(query, "*/"); index >= 0 {
				query = strings.TrimSpace(query[index+2:])
				continue
			}
			return ""
		}
		break
	}
	for field := range strings.FieldsSeq(query) {
		return strings.ToUpper(field)
	}
	return ""
}

func driverExec(ctx context.Context, conn driver.Conn, query string, args []driver.NamedValue) (driver.Result, error) {
	ex, ok := conn.(driver.ExecerContext)
	if !ok {
		return nil, fmt.Errorf("%w: driver does not support ExecContext", ErrUnavailable)
	}
	return ex.ExecContext(ctx, query, args)
}

func driverQuery(ctx context.Context, conn driver.Conn, query string, args []driver.NamedValue) (driver.Rows, error) {
	q, ok := conn.(driver.QueryerContext)
	if !ok {
		return nil, fmt.Errorf("%w: driver does not support QueryContext", ErrUnavailable)
	}
	return q.QueryContext(ctx, query, args)
}

func advanceAppliedConn(ctx context.Context, conn driver.Conn, applied int64) error {
	args := []driver.NamedValue{{Ordinal: 1, Value: applied}}
	result, err := driverExec(ctx, conn, `UPDATE `+journalStateTable+` SET applied=? WHERE id=1`, args)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%w: missing journal checkpoint row", ErrUnavailable)
	}
	return nil
}

// commitJournaled 在 SQLite 提交前持久化本事务行事实并推进 applied 水位。
// 只有 journal 已追加后出现的 checkpoint/Commit 失败才 poison；收集阶段的
// ctx 取消、校验或过大错误没有持久事实，仅回滚，避免一次用户取消停写整个 Store。
func commitJournaled(ctx context.Context, tx driver.Tx, conn driver.Conn, j *sessionjournal.Journal, binding *journalBinding) error {
	payloads, err := collectJournalPayloads(ctx, conn)
	if err != nil {
		return errors.Join(err, tx.Rollback())
	}
	appended := len(payloads) > 0
	if appended {
		if err = appendJournalBatch(ctx, conn, j, binding, payloads); err != nil {
			return errors.Join(err, tx.Rollback())
		}
	}
	if hook := binding.commitHook(); hook != nil {
		if err = hook(); err != nil {
			rbErr := tx.Rollback()
			if appended {
				binding.fail(err)
			}
			return errors.Join(ErrUnavailable, err, rbErr)
		}
	}
	if err = tx.Commit(); err != nil {
		if appended {
			binding.fail(err)
		}
		return err
	}
	return nil
}

// appendJournalBatch 持久化行事实并在收尾上下文推进 SQLite 水位。
// 到这里 journal 已可能持久化，任何失败都必须 poison，不能放行后续写。
func appendJournalBatch(ctx context.Context, conn driver.Conn, j *sessionjournal.Journal, binding *journalBinding, payloads [][]byte) error {
	positions, err := j.AppendBatch(payloads)
	if err != nil {
		binding.fail(err)
		return errors.Join(ErrUnavailable, err)
	}
	if len(positions) != len(payloads) {
		err = fmt.Errorf("%w: journal returned %d positions for %d payloads", ErrUnavailable, len(positions), len(payloads))
		binding.fail(err)
		return err
	}
	applied, err := journalApplied(positions[len(positions)-1].Sequence)
	if err != nil {
		binding.fail(err)
		return err
	}
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), journalFinishTimeout)
	defer cancel()
	if err = advanceAppliedConn(finishCtx, conn, applied); err != nil {
		binding.fail(err)
		return errors.Join(ErrUnavailable, err)
	}
	return nil
}

func beginJournalTx(ctx context.Context, conn driver.Conn) (driver.Tx, error) {
	starter, ok := conn.(driver.ConnBeginTx)
	if !ok {
		return nil, fmt.Errorf("%w: driver does not support transactions", ErrUnavailable)
	}
	return starter.BeginTx(ctx, driver.TxOptions{})
}

func (c *stateConn) journalExec(ctx context.Context, query string, args []driver.NamedValue, stmt driver.Stmt) (driver.Result, error) {
	release, j, err := c.journal.prepareCommit()
	if err != nil {
		return nil, err
	}
	defer release()
	if j == nil {
		return nil, errors.Join(ErrUnavailable, sessionjournal.ErrClosed)
	}
	tx, err := beginJournalTx(ctx, c.Conn)
	if err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	var result driver.Result
	if stmt != nil {
		execer, ok := stmt.(driver.StmtExecContext)
		if !ok {
			return nil, fmt.Errorf("%w: statement does not support ExecContext", ErrUnavailable)
		}
		result, err = execer.ExecContext(ctx, args)
	} else {
		result, err = driverExec(ctx, c.Conn, query, args)
	}
	if err != nil {
		return nil, err
	}
	if err = commitStateJournaled(ctx, tx, c.Conn, j, c.journal, c.wake); err != nil {
		return nil, err
	}
	committed = true
	return result, nil
}

func (c *stateConn) journalQuery(ctx context.Context, query string, args []driver.NamedValue, stmt driver.Stmt) (driver.Rows, error) {
	release, j, err := c.journal.prepareCommit()
	if err != nil {
		return nil, err
	}
	if j == nil {
		release()
		return nil, errors.Join(ErrUnavailable, sessionjournal.ErrClosed)
	}
	tx, err := beginJournalTx(ctx, c.Conn)
	if err != nil {
		release()
		return nil, err
	}
	var rows driver.Rows
	if stmt != nil {
		queryer, ok := stmt.(driver.StmtQueryContext)
		if !ok {
			_ = tx.Rollback()
			release()
			return nil, fmt.Errorf("%w: statement does not support QueryContext", ErrUnavailable)
		}
		rows, err = queryer.QueryContext(ctx, args)
	} else {
		rows, err = driverQuery(ctx, c.Conn, query, args)
	}
	if err != nil {
		_ = tx.Rollback()
		release()
		return nil, err
	}
	return &journalWriteRows{ctx: ctx, rows: rows, tx: tx, conn: c.Conn, state: c, journal: j, binding: c.journal, release: release}, nil
}

// journalWriteRows 把 INSERT/UPDATE/DELETE RETURNING 的提交延后到行集完成。
// 提前 Close 会先排空语句再提交，避免把未走完的 DML 当作成功。
type journalWriteRows struct {
	ctx     context.Context
	rows    driver.Rows
	tx      driver.Tx
	conn    driver.Conn
	state   *stateConn
	journal *sessionjournal.Journal
	binding *journalBinding
	release func()

	once     sync.Once
	finished bool
	err      error
}

func (r *journalWriteRows) Columns() []string { return r.rows.Columns() }

func (r *journalWriteRows) Next(dest []driver.Value) error {
	err := r.rows.Next(dest)
	if err == nil {
		return nil
	}
	if errors.Is(err, io.EOF) {
		r.finish()
		if r.err != nil {
			return r.err
		}
		return io.EOF
	}
	r.fail(err)
	return err
}

func (r *journalWriteRows) Close() error {
	r.once.Do(func() {
		if r.finished {
			return
		}
		dest := make([]driver.Value, len(r.rows.Columns()))
		var err error
		for {
			if err = r.rows.Next(dest); err != nil {
				break
			}
		}
		if !errors.Is(err, io.EOF) {
			r.failLocked(err)
			return
		}
		r.finishLocked()
	})
	return r.err
}

func (r *journalWriteRows) finish() {
	r.once.Do(r.finishLocked)
}

func (r *journalWriteRows) fail(err error) {
	r.once.Do(func() { r.failLocked(err) })
}

func (r *journalWriteRows) failLocked(err error) {
	if r.finished {
		return
	}
	r.finished = true
	_ = r.tx.Rollback()
	_ = r.rows.Close()
	r.err = err
	r.release()
}

func (r *journalWriteRows) finishLocked() {
	if r.finished {
		return
	}
	r.finished = true
	closeErr := r.rows.Close()
	if closeErr != nil {
		_ = r.tx.Rollback()
		r.err = errors.Join(ErrUnavailable, closeErr)
		r.release()
		return
	}
	if err := commitStateJournaled(r.ctx, r.tx, r.conn, r.journal, r.binding, r.state.wake); err != nil {
		r.err = err
		r.release()
		return
	}
	r.release()
}
