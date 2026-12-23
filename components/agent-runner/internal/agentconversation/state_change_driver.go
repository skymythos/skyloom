package agentconversation

import (
	"context"
	"database/sql/driver"
	"errors"
	"io"
	"sync"
)

// stateConnector 在 driver 边界观察提交，并在真正提交 SQLite 前把本事务
// 已验证的行事实写入权威 journal。唤醒可以多发；失败、回滚与尚未关闭的
// RETURNING 行集不能被当作已提交变化。
type stateConnector struct {
	driver.Connector
	wake    *stateChangeWake
	journal *journalBinding
}

func (c stateConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &stateConn{Conn: conn, wake: c.wake, journal: c.journal}, nil
}

type stateConn struct {
	driver.Conn
	wake    *stateChangeWake
	journal *journalBinding
	inTx    bool
}

func (c *stateConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}
func (c *stateConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if err := c.journal.check(); err != nil {
		return nil, err
	}
	tx, err := c.Conn.(driver.ConnBeginTx).BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	c.inTx = true
	return &stateTx{Tx: tx, conn: c, ctx: ctx, readOnly: opts.ReadOnly}, nil
}
func (c *stateConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if err := c.journal.check(); err != nil {
		return nil, err
	}
	txBound := c.inTx
	if txBound {
		result, err := c.Conn.(driver.ExecerContext).ExecContext(ctx, query, args)
		return result, err
	}
	if !c.journal.journaling() || !journalWriteStatement(query) {
		result, err := c.Conn.(driver.ExecerContext).ExecContext(ctx, query, args)
		if err == nil && journalWriteStatement(query) {
			c.wake.signal()
		}
		return result, err
	}
	return c.journalExec(ctx, query, args, nil)
}
func (c *stateConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if err := c.journal.check(); err != nil {
		return nil, err
	}
	if c.inTx || !c.journal.journaling() || !journalWriteQuery(query) {
		rows, err := c.Conn.(driver.QueryerContext).QueryContext(ctx, query, args)
		if err != nil {
			return nil, err
		}
		return &stateRows{Rows: rows, conn: c, writes: journalWriteQuery(query)}, nil
	}
	return c.journalQuery(ctx, query, args, nil)
}
func (c *stateConn) Prepare(query string) (driver.Stmt, error) {
	return c.PrepareContext(context.Background(), query)
}
func (c *stateConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	if err := c.journal.check(); err != nil {
		return nil, err
	}
	stmt, err := c.Conn.(driver.ConnPrepareContext).PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	return &stateStmt{Stmt: stmt, conn: c, query: query}, nil
}

// 保留 SQLite 对中断/失效连接的识别，不能因添加唤醒装饰而把坏连接重新放回池。
func (c *stateConn) ResetSession(ctx context.Context) error {
	return c.Conn.(driver.SessionResetter).ResetSession(ctx)
}
func (c *stateConn) IsValid() bool                  { return c.Conn.(driver.Validator).IsValid() }
func (c *stateConn) Ping(ctx context.Context) error { return c.Conn.(driver.Pinger).Ping(ctx) }

type stateStmt struct {
	driver.Stmt
	conn  *stateConn
	query string
}

func (s *stateStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	if err := s.conn.journal.check(); err != nil {
		return nil, err
	}
	if s.conn.inTx || !s.conn.journal.journaling() || !journalWriteStatement(s.query) {
		result, err := s.Stmt.(driver.StmtExecContext).ExecContext(ctx, args)
		if err == nil && !s.conn.inTx && journalWriteStatement(s.query) {
			s.conn.wake.signal()
		}
		return result, err
	}
	return s.conn.journalExec(ctx, s.query, args, s.Stmt)
}
func (s *stateStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	if err := s.conn.journal.check(); err != nil {
		return nil, err
	}
	if s.conn.inTx || !s.conn.journal.journaling() || !journalWriteQuery(s.query) {
		rows, err := s.Stmt.(driver.StmtQueryContext).QueryContext(ctx, args)
		if err != nil {
			return nil, err
		}
		return &stateRows{Rows: rows, conn: s.conn, writes: journalWriteQuery(s.query)}, nil
	}
	return s.conn.journalQuery(ctx, s.query, args, s.Stmt)
}

type stateTx struct {
	driver.Tx
	conn     *stateConn
	ctx      context.Context
	readOnly bool
}

func (t *stateTx) Commit() error {
	if t.readOnly {
		err := t.Tx.Commit()
		t.conn.inTx = false
		return err
	}
	release, j, err := t.conn.journal.prepareCommit()
	if err != nil {
		_ = t.Tx.Rollback()
		t.conn.inTx = false
		return err
	}
	defer release()
	if j == nil {
		err = t.Tx.Commit()
		t.conn.inTx = false
		if err == nil {
			t.conn.wake.signal()
		}
		return err
	}
	err = commitStateJournaled(t.ctx, t.Tx, t.conn.Conn, j, t.conn.journal, t.conn.wake)
	t.conn.inTx = false
	if err != nil {
		return err
	}
	return nil
}
func (t *stateTx) Rollback() error {
	err := t.Tx.Rollback()
	t.conn.inTx = false
	return err
}

// stateRows 延迟自动提交语句的唤醒到行集释放之后，覆盖 INSERT/UPDATE RETURNING。
type stateRows struct {
	driver.Rows
	conn   *stateConn
	writes bool
	once   sync.Once
}

func (r *stateRows) Close() error {
	err := r.Rows.Close()
	if err == nil {
		r.signal()
	}
	return err
}
func (r *stateRows) Next(dest []driver.Value) error {
	err := r.Rows.Next(dest)
	if errors.Is(err, io.EOF) {
		r.signal()
	}
	return err
}
func (r *stateRows) signal() {
	r.once.Do(func() {
		if r.writes && !r.conn.inTx {
			r.conn.wake.signal()
		}
	})
}
