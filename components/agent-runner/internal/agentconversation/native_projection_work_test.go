package agentconversation

import (
	"context"
	"database/sql/driver"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"modernc.org/sqlite"
)

type projectionProbeConnector struct {
	driver.Connector
	queries, frames atomic.Int64
}

func (p *projectionProbeConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := p.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &projectionProbeConn{Conn: conn, probe: p}, nil
}

type projectionProbeConn struct {
	driver.Conn
	probe *projectionProbeConnector
}

func (c *projectionProbeConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := c.Conn.(driver.QueryerContext).QueryContext(ctx, query, args)
	if err != nil || !strings.Contains(query, `SELECT json_extract(document,'$.data') FROM events WHERE conversation=`) {
		return rows, err
	}
	c.probe.queries.Add(1)
	return &projectionProbeRows{Rows: rows, probe: c.probe}, nil
}

func (c *projectionProbeConn) BeginTx(ctx context.Context, options driver.TxOptions) (driver.Tx, error) {
	return c.Conn.(driver.ConnBeginTx).BeginTx(ctx, options)
}
func (c *projectionProbeConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	return c.Conn.(driver.ExecerContext).ExecContext(ctx, query, args)
}
func (c *projectionProbeConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	return c.Conn.(driver.ConnPrepareContext).PrepareContext(ctx, query)
}
func (c *projectionProbeConn) ResetSession(ctx context.Context) error {
	return c.Conn.(driver.SessionResetter).ResetSession(ctx)
}
func (c *projectionProbeConn) IsValid() bool { return c.Conn.(driver.Validator).IsValid() }
func (c *projectionProbeConn) Ping(ctx context.Context) error {
	return c.Conn.(driver.Pinger).Ping(ctx)
}

type projectionProbeRows struct {
	driver.Rows
	probe *projectionProbeConnector
}

func (r *projectionProbeRows) Next(values []driver.Value) error {
	err := r.Rows.Next(values)
	if err == nil {
		r.probe.frames.Add(1)
	}
	return err
}

func TestNativeProjectionReadsOldFramesOnlyForMissingCheckpoint(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	connector, err := sqlite.NewConnector(filepath.Join(root, "conversations.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	probe := &projectionProbeConnector{Connector: connector}
	s, err := openValidatedStore(root, "owner", false, probe)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	q := startContentTurn(t, s, "count-history-work")
	appendFrames := func(first, last int) {
		t.Helper()
		frames := make([]native.Event, 0, last-first+1)
		for i := first; i <= last; i++ {
			frames = append(frames, native.Event{Sequence: uint64(i), Kind: "message", Text: "字"})
		}
		if err := s.AppendNativeBatch(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID, frames); err != nil {
			t.Fatal(err)
		}
	}
	appendFrames(1, 200)
	probe.queries.Store(0)
	probe.frames.Store(0)
	for i := 201; i <= 300; i++ {
		appendFrames(i, i)
	}
	if probe.queries.Load() != 0 || probe.frames.Load() != 0 {
		t.Fatalf("steady append reread %d history frames in %d queries", probe.frames.Load(), probe.queries.Load())
	}
	if _, err = s.db.Exec(`DELETE FROM native_projections WHERE turn=?`, q.Turn.ID); err != nil {
		t.Fatal(err)
	}
	appendFrames(301, 301)
	if probe.queries.Load() != 1 || probe.frames.Load() != 300 {
		t.Fatalf("legacy backfill=%d queries/%d frames", probe.queries.Load(), probe.frames.Load())
	}
	appendFrames(302, 302)
	if probe.queries.Load() != 1 || probe.frames.Load() != 300 {
		t.Fatal("checkpoint did not stop subsequent replay")
	}
	if got := storedContentMessage(t, s, q.Turn.ID+"-reply").Text; got != strings.Repeat("字", 302) {
		t.Fatalf("incremental body differs: %d bytes", len(got))
	}
	t.Log("100次单帧追加：原始历史帧重读0；缺检查点时回填300帧一次，后续追加不再重放")
}
