package agentconversation

import (
	"context"
	"database/sql/driver"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/sessionjournal"
)

// 以下 fake 只模拟 driver 边界的成功/失败，不重新实现 journal 语义。

type journalDriverRows struct {
	columns  []string
	values   [][]driver.Value
	err      error
	closeErr error
}

func (r *journalDriverRows) Columns() []string { return r.columns }
func (r *journalDriverRows) Close() error      { return r.closeErr }
func (r *journalDriverRows) Next(dest []driver.Value) error {
	if len(r.values) > 0 {
		copy(dest, r.values[0])
		r.values = r.values[1:]
		return nil
	}
	if r.err != nil {
		return r.err
	}
	return io.EOF
}

type journalDriverResult struct {
	affected    int64
	affectedErr error
}

func (r journalDriverResult) LastInsertId() (int64, error) { return 0, nil }
func (r journalDriverResult) RowsAffected() (int64, error) { return r.affected, r.affectedErr }

type journalDriverTx struct {
	committed  bool
	rolledBack bool
	commitErr  error
}

func (t *journalDriverTx) Commit() error   { t.committed = true; return t.commitErr }
func (t *journalDriverTx) Rollback() error { t.rolledBack = true; return nil }

type journalDriverConn struct {
	query    func(string) (driver.Rows, error)
	exec     func(string) (driver.Result, error)
	begin    func(context.Context, driver.TxOptions) (driver.Tx, error)
	prepared driver.Stmt
}

func (c *journalDriverConn) Prepare(string) (driver.Stmt, error) {
	if c.prepared != nil {
		return c.prepared, nil
	}
	return nil, errors.New("prepare unsupported")
}
func (c *journalDriverConn) Close() error { return nil }
func (c *journalDriverConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}
func (c *journalDriverConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if c.begin != nil {
		return c.begin(ctx, opts)
	}
	return &journalDriverTx{}, nil
}
func (c *journalDriverConn) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	if c.exec != nil {
		return c.exec(query)
	}
	return journalDriverResult{affected: 1}, nil
}
func (c *journalDriverConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	if c.query != nil {
		return c.query(query)
	}
	return &journalDriverRows{}, nil
}

// journalDriverPlainConn 故意不实现 Execer/Queryer/BeginTx，用于验证 fail closed。
type journalDriverPlainConn struct{}

func (journalDriverPlainConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("prepare unsupported")
}
func (journalDriverPlainConn) Close() error              { return nil }
func (journalDriverPlainConn) Begin() (driver.Tx, error) { return nil, errors.New("begin unsupported") }

// journalDriverPlainStmt 只有旧的 driver.Stmt 方法，不实现上下文扩展。
type journalDriverPlainStmt struct{}

func (journalDriverPlainStmt) Close() error  { return nil }
func (journalDriverPlainStmt) NumInput() int { return -1 }
func (journalDriverPlainStmt) Exec([]driver.Value) (driver.Result, error) {
	return nil, errors.New("exec unsupported")
}
func (journalDriverPlainStmt) Query([]driver.Value) (driver.Rows, error) {
	return nil, errors.New("query unsupported")
}

func journalDriverJournal(t *testing.T) *sessionjournal.Journal {
	t.Helper()
	j, err := sessionjournal.Open(filepath.Join(t.TempDir(), "driver.journal"), sessionjournal.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = j.Close() })
	return j
}

func journalDriverChangeRows() [][]driver.Value {
	return [][]driver.Value{{
		"metadata", "upsert",
		`[{"c":"key","t":"text","v":"driver-key"}]`,
		`{"key":{"t":"text","v":"driver-key"},"value":{"t":"text","v":"1"}}`,
	}}
}

func journalDriverConnWithChanges(changes [][]driver.Value) *journalDriverConn {
	return &journalDriverConn{query: func(query string) (driver.Rows, error) {
		switch {
		case strings.Contains(query, journalChangesTable):
			return &journalDriverRows{columns: []string{"tbl", "op", "key", "doc"}, values: changes}, nil
		case strings.Contains(query, "sqlite_sequence"):
			return &journalDriverRows{columns: []string{"name", "seq"}}, nil
		default:
			return &journalDriverRows{}, nil
		}
	}}
}

func journalDriverActiveBinding(j *sessionjournal.Journal) *journalBinding {
	return &journalBinding{journal: j, mode: journalBindingActive}
}

func TestJournalDriverKeywordRouting(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"":                         "",
		"   \n\t":                  "",
		"-- hint\n  INSERT INTO t": "INSERT",
		"-- no newline":            "",
		"/* hint */ update t":      "UPDATE",
		"/* unterminated":          "",
		"insert into t values (1)": "INSERT",
	}
	for input, want := range cases {
		if got := firstSQLKeyword(input); got != want {
			t.Fatalf("firstSQLKeyword(%q)=%q want %q", input, got, want)
		}
	}
	if journalWriteStatement("-- comment\nPRAGMA foreign_keys=ON") {
		t.Fatal("comment-prefixed PRAGMA was treated as a write")
	}
	if !journalWriteStatement("-- comment\nDELETE FROM t") {
		t.Fatal("comment-prefixed DELETE was not treated as a write")
	}
	if !journalWriteQuery("WITH x AS (SELECT 1) INSERT INTO t SELECT * FROM x") {
		t.Fatal("WITH write query was not transaction bound")
	}
	if journalWriteQuery("SELECT 1") {
		t.Fatal("plain SELECT was transaction bound")
	}
}

func TestJournalDriverUnsupportedConnectionsFailClosed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	if _, err := driverExec(ctx, journalDriverPlainConn{}, "SELECT 1", nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("driverExec unsupported conn error = %v", err)
	}
	if _, err := driverQuery(ctx, journalDriverPlainConn{}, "SELECT 1", nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("driverQuery unsupported conn error = %v", err)
	}
	if _, err := beginJournalTx(ctx, journalDriverPlainConn{}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("beginJournalTx unsupported conn error = %v", err)
	}
}

func TestJournalDriverAdvanceAppliedErrors(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	execErr := &journalDriverConn{exec: func(string) (driver.Result, error) { return nil, errors.New("exec failed") }}
	if err := advanceAppliedConn(ctx, execErr, 3); err == nil {
		t.Fatal("advanceAppliedConn ignored exec error")
	}
	affectedErr := &journalDriverConn{exec: func(string) (driver.Result, error) {
		return journalDriverResult{affectedErr: errors.New("affected failed")}, nil
	}}
	if err := advanceAppliedConn(ctx, affectedErr, 3); err == nil {
		t.Fatal("advanceAppliedConn ignored RowsAffected error")
	}
	missing := &journalDriverConn{exec: func(string) (driver.Result, error) {
		return journalDriverResult{affected: 0}, nil
	}}
	if err := advanceAppliedConn(ctx, missing, 3); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("missing checkpoint error = %v", err)
	}
}

func TestJournalDriverCommitClassification(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	t.Run("collect-error-rolls-back-without-poison", func(t *testing.T) {
		binding := &journalBinding{}
		tx := &journalDriverTx{}
		conn := &journalDriverConn{query: func(string) (driver.Rows, error) { return nil, errors.New("read failed") }}
		if err := commitJournaled(ctx, tx, conn, journalDriverJournal(t), binding); err == nil {
			t.Fatal("collect failure was ignored")
		}
		if !tx.rolledBack || binding.failure() != nil {
			t.Fatalf("rollback=%t poison=%v", tx.rolledBack, binding.failure())
		}
	})
	t.Run("append-error-poisons", func(t *testing.T) {
		j := journalDriverJournal(t)
		if err := j.Close(); err != nil {
			t.Fatal(err)
		}
		binding := &journalBinding{}
		tx := &journalDriverTx{}
		if err := commitJournaled(ctx, tx, journalDriverConnWithChanges(journalDriverChangeRows()), j, binding); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("append error = %v", err)
		}
		if !tx.rolledBack || binding.failure() == nil {
			t.Fatalf("rollback=%t poison=%v", tx.rolledBack, binding.failure())
		}
	})
	t.Run("commit-error-after-append-poisons", func(t *testing.T) {
		binding := &journalBinding{}
		tx := &journalDriverTx{commitErr: errors.New("commit failed")}
		if err := commitJournaled(ctx, tx, journalDriverConnWithChanges(journalDriverChangeRows()), journalDriverJournal(t), binding); err == nil {
			t.Fatal("commit failure was ignored")
		}
		if binding.failure() == nil {
			t.Fatal("commit failure after append did not poison")
		}
	})
	t.Run("commit-error-without-changes-does-not-poison", func(t *testing.T) {
		binding := &journalBinding{}
		tx := &journalDriverTx{commitErr: errors.New("commit failed")}
		if err := commitJournaled(ctx, tx, journalDriverConnWithChanges(nil), journalDriverJournal(t), binding); err == nil {
			t.Fatal("read-only commit failure was ignored")
		}
		if binding.failure() != nil {
			t.Fatalf("empty commit poisoned binding: %v", binding.failure())
		}
	})
	t.Run("advance-error-poisons", func(t *testing.T) {
		binding := &journalBinding{}
		conn := &journalDriverConn{exec: func(string) (driver.Result, error) {
			return nil, errors.New("checkpoint failed")
		}}
		if err := appendJournalBatch(ctx, conn, journalDriverJournal(t), binding, [][]byte{[]byte("payload")}); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("advance error = %v", err)
		}
		if binding.failure() == nil {
			t.Fatal("advance failure did not poison")
		}
	})
}

func TestJournalDriverStateConnRoutingFailures(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wake := newStateChangeWake()
	closed := &journalBinding{mode: journalBindingClosed}
	activeNil := &journalBinding{mode: journalBindingActive}
	active := journalDriverActiveBinding(journalDriverJournal(t))

	if _, err := (&stateConn{Conn: &journalDriverConn{}, journal: closed, wake: wake}).journalExec(ctx, "UPDATE t SET a=1", nil, nil); err == nil {
		t.Fatal("journalExec accepted closed binding")
	}
	if _, err := (&stateConn{Conn: &journalDriverConn{}, journal: activeNil, wake: wake}).journalExec(ctx, "UPDATE t SET a=1", nil, nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("journalExec nil journal error = %v", err)
	}
	beginErr := &journalDriverConn{begin: func(context.Context, driver.TxOptions) (driver.Tx, error) {
		return nil, errors.New("begin failed")
	}}
	if _, err := (&stateConn{Conn: beginErr, journal: active, wake: wake}).journalExec(ctx, "UPDATE t SET a=1", nil, nil); err == nil {
		t.Fatal("journalExec ignored begin failure")
	}
	if _, err := (&stateConn{Conn: &journalDriverConn{}, journal: active, wake: wake}).journalExec(ctx, "UPDATE t SET a=1", nil, journalDriverPlainStmt{}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("journalExec plain stmt error = %v", err)
	}

	if _, err := (&stateConn{Conn: &journalDriverConn{}, journal: closed, wake: wake}).journalQuery(ctx, "UPDATE t SET a=1 RETURNING a", nil, nil); err == nil {
		t.Fatal("journalQuery accepted closed binding")
	}
	if _, err := (&stateConn{Conn: &journalDriverConn{}, journal: activeNil, wake: wake}).journalQuery(ctx, "UPDATE t SET a=1 RETURNING a", nil, nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("journalQuery nil journal error = %v", err)
	}
	if _, err := (&stateConn{Conn: beginErr, journal: active, wake: wake}).journalQuery(ctx, "UPDATE t SET a=1 RETURNING a", nil, nil); err == nil {
		t.Fatal("journalQuery ignored begin failure")
	}
	if _, err := (&stateConn{Conn: &journalDriverConn{}, journal: active, wake: wake}).journalQuery(ctx, "UPDATE t SET a=1 RETURNING a", nil, journalDriverPlainStmt{}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("journalQuery plain stmt error = %v", err)
	}
	queryErr := &journalDriverConn{query: func(string) (driver.Rows, error) { return nil, errors.New("query failed") }}
	if _, err := (&stateConn{Conn: queryErr, journal: active, wake: wake}).journalQuery(ctx, "UPDATE t SET a=1 RETURNING a", nil, nil); err == nil {
		t.Fatal("journalQuery ignored driver query failure")
	}
}

func TestJournalDriverWriteRowsLifecycle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	t.Run("next-error-fails-without-commit", func(t *testing.T) {
		tx := &journalDriverTx{}
		released := 0
		rows := &journalWriteRows{ctx: ctx, rows: &journalDriverRows{columns: []string{"a"}, err: errors.New("stream failed")},
			tx: tx, release: func() { released++ }}
		if err := rows.Next(make([]driver.Value, 1)); err == nil {
			t.Fatal("Next ignored stream error")
		}
		if !tx.rolledBack || released != 1 {
			t.Fatalf("rollback=%t released=%d", tx.rolledBack, released)
		}
	})
	t.Run("next-eof-commit-error", func(t *testing.T) {
		binding := &journalBinding{}
		rows := &journalWriteRows{ctx: ctx, rows: &journalDriverRows{columns: []string{"a"}},
			tx: &journalDriverTx{commitErr: errors.New("commit failed")}, conn: journalDriverConnWithChanges(nil),
			state: &stateConn{wake: newStateChangeWake()}, journal: journalDriverJournal(t), binding: binding, release: func() {}}
		if err := rows.Next(make([]driver.Value, 1)); err == nil {
			t.Fatal("Next hid commit failure")
		}
	})
	t.Run("close-drain-error", func(t *testing.T) {
		tx := &journalDriverTx{}
		released := 0
		rows := &journalWriteRows{ctx: ctx, rows: &journalDriverRows{columns: []string{"a"}, err: errors.New("drain failed")},
			tx: tx, release: func() { released++ }}
		if err := rows.Close(); err == nil {
			t.Fatal("Close ignored drain error")
		}
		if !tx.rolledBack || released != 1 {
			t.Fatalf("rollback=%t released=%d", tx.rolledBack, released)
		}
	})
	t.Run("close-finished-is-noop", func(t *testing.T) {
		rows := &journalWriteRows{finished: true, rows: &journalDriverRows{columns: []string{"a"}}, release: func() {}}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
		rows.finishLocked()
	})
	t.Run("rows-close-error-rolls-back", func(t *testing.T) {
		tx := &journalDriverTx{}
		released := 0
		rows := &journalWriteRows{ctx: ctx, rows: &journalDriverRows{columns: []string{"a"}, closeErr: errors.New("close failed")},
			tx: tx, release: func() { released++ }}
		if err := rows.Close(); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("Close error = %v", err)
		}
		if !tx.rolledBack || released != 1 {
			t.Fatalf("rollback=%t released=%d", tx.rolledBack, released)
		}
	})
	t.Run("successful-close-signals-wake", func(t *testing.T) {
		wake := newStateChangeWake()
		changes := wake.subscribe()
		rows := &journalWriteRows{ctx: ctx, rows: &journalDriverRows{columns: []string{"a"}},
			tx: &journalDriverTx{}, conn: journalDriverConnWithChanges(nil), state: &stateConn{wake: wake},
			journal: journalDriverJournal(t), binding: &journalBinding{}, release: func() {}}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
		select {
		case <-changes:
		default:
			t.Fatal("successful RETURNING close did not signal wake")
		}
	})
}

func TestJournalDriverPreparedStatementsJournal(t *testing.T) {
	t.Parallel()
	s := openJournalStore(t, canonicalTemp(t))
	insert, err := s.db.Prepare(`INSERT INTO metadata(key,value) VALUES(?,?)`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = insert.Close() }()
	if _, err = insert.Exec(`prepared-key`, "1"); err != nil {
		t.Fatalf("prepared exec: %v", err)
	}
	if err = insert.Close(); err != nil {
		t.Fatal(err)
	}
	query, err := s.db.Prepare(`INSERT INTO metadata(key,value) VALUES(?,?) RETURNING key`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = query.Close() }()
	rows, err := query.Query(`prepared-returning`, "1")
	if err != nil {
		t.Fatalf("prepared returning: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var key string
	if !rows.Next() {
		t.Fatal("prepared RETURNING produced no rows")
	}
	if err = rows.Scan(&key); err != nil || key != "prepared-returning" {
		t.Fatalf("prepared returning key=%q err=%v", key, err)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	if err = rows.Close(); err != nil {
		t.Fatal(err)
	}
	if err = query.Close(); err != nil {
		t.Fatal(err)
	}

	tx, err := s.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	update, err := tx.Prepare(`UPDATE metadata SET value='2' WHERE key=?`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = update.Close() }()
	if _, err = update.Exec(`prepared-key`); err != nil {
		t.Fatalf("in-tx prepared update: %v", err)
	}
	selectStmt, err := tx.Prepare(`SELECT value FROM metadata WHERE key=?`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = selectStmt.Close() }()
	selected, err := selectStmt.Query(`prepared-key`)
	if err != nil {
		t.Fatalf("in-tx prepared select: %v", err)
	}
	defer func() { _ = selected.Close() }()
	var value string
	if !selected.Next() {
		t.Fatal("in-tx prepared select produced no rows")
	}
	if err = selected.Scan(&value); err != nil || value != "2" {
		t.Fatalf("in-tx prepared value=%q err=%v", value, err)
	}
	if err = selected.Err(); err != nil {
		t.Fatal(err)
	}
	if err = selected.Close(); err != nil {
		t.Fatal(err)
	}
	if err = selectStmt.Close(); err != nil {
		t.Fatal(err)
	}
	if err = update.Close(); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err = s.db.QueryRow(`SELECT value FROM metadata WHERE key='prepared-key'`).Scan(&value); err != nil || value != "2" {
		t.Fatalf("committed prepared value=%q err=%v", value, err)
	}
}

func TestJournalDriverStateTxCommitFailures(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	closed := &journalBinding{mode: journalBindingClosed}
	tx := &journalDriverTx{}
	state := &stateTx{Tx: tx, conn: &stateConn{Conn: &journalDriverConn{}, journal: closed, wake: newStateChangeWake()}, ctx: ctx}
	if err := state.Commit(); err == nil {
		t.Fatal("stateTx commit accepted closed binding")
	}
	if !tx.rolledBack {
		t.Fatal("stateTx did not roll back after prepareCommit failure")
	}

	binding := &journalBinding{journal: journalDriverJournal(t), mode: journalBindingActive,
		beforeProjectionCommit: func() error { return errors.New("hook failed") }}
	conn := &stateConn{Conn: journalDriverConnWithChanges(journalDriverChangeRows()), journal: binding, wake: newStateChangeWake()}
	failing := &stateTx{Tx: &journalDriverTx{}, conn: conn, ctx: ctx}
	if err := failing.Commit(); err == nil {
		t.Fatal("stateTx commit ignored journal failure")
	}
	if conn.journal.failure() == nil {
		t.Fatal("stateTx commit failure after append did not poison")
	}
}
