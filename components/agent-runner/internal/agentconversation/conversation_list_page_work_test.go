package agentconversation

import (
	"context"
	"database/sql/driver"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"modernc.org/sqlite"
)

type directoryProbeConnector struct {
	driver.Connector
	pageRows, legacyRows atomic.Int64
}

func (p *directoryProbeConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := p.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	// 复用现有测试的透明驱动转发；底层仍是生产 SQLite 和 journal。
	forward := &projectionProbeConn{Conn: conn, probe: &projectionProbeConnector{}}
	return &directoryProbeConn{projectionProbeConn: forward, probe: p}, nil
}

type directoryProbeConn struct {
	*projectionProbeConn
	probe *directoryProbeConnector
}

func (c *directoryProbeConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := c.Conn.(driver.QueryerContext).QueryContext(ctx, query, args)
	if err != nil {
		return nil, err
	}
	if query == conversationListPageSQL {
		return &directoryProbeRows{Rows: rows, count: &c.probe.pageRows}, nil
	}
	if strings.HasPrefix(query, "SELECT c.document,(SELECT count(*) FROM turns") {
		return &directoryProbeRows{Rows: rows, count: &c.probe.legacyRows}, nil
	}
	return rows, nil
}

type directoryProbeRows struct {
	driver.Rows
	count *atomic.Int64
}

func (r *directoryProbeRows) Next(values []driver.Value) error {
	err := r.Rows.Next(values)
	if err == nil && values[0] != nil {
		r.count.Add(1)
	}
	return err
}

func openDirectoryProbe(t *testing.T) (*Store, *directoryProbeConnector) {
	t.Helper()
	if err := registerConversationListTime(); err != nil {
		t.Fatal(err)
	}
	root := canonicalTemp(t)
	connector, err := sqlite.NewConnector(filepath.Join(root, "conversations.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	probe := &directoryProbeConnector{Connector: connector}
	s, err := openValidatedStore(root, "owner", false, probe)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, probe
}

func TestConversationListPageBoundsTransferredRows(t *testing.T) {
	t.Parallel()
	var pageBytes int
	for _, count := range []int{200, 2000, 10000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			s, probe := openDirectoryProbe(t)
			seedDirectoryProbe(t, s, count)
			legacy, err := s.List(t.Context(), "followup-workspace")
			if err != nil || len(legacy) != count || probe.legacyRows.Load() != int64(count) {
				t.Fatalf("legacy rows=%d driver=%d err=%v", len(legacy), probe.legacyRows.Load(), err)
			}
			query := api.ConversationListQuery{Limit: 20}
			page, err := s.ListPage(t.Context(), "followup-workspace", query)
			if err != nil || page.Total != count || len(page.Items) != 20 || probe.pageRows.Load() != 20 {
				t.Fatalf("bounded page=%+v driver rows=%d err=%v", page, probe.pageRows.Load(), err)
			}
			full, items := encode(legacy), encode(page.Items)
			if pageBytes == 0 {
				pageBytes = len(items)
			}
			if len(items) != pageBytes || page.Items[0].ID != legacy[0].ID {
				t.Fatalf("page identity/size changed: %d expected=%d", len(items), pageBytes)
			}
			t.Logf("directory=%d legacy_document_rows=%d page_document_rows=%d legacy_json_bytes=%d page_items_json_bytes=%d page_rpc_data_bytes=%d", count, probe.legacyRows.Load(), probe.pageRows.Load(), len(full), len(items), len(encode(page)))
			t.Log(eventIndexPlan(t, s.db, conversationListPageSQL, []any{"followup-workspace", "[]", 20, 0}))
		})
	}
}

func seedDirectoryProbe(t *testing.T, s *Store, count int) {
	t.Helper()
	_, err := s.db.ExecContext(t.Context(), `WITH RECURSIVE numbers(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM numbers WHERE n<?)
INSERT INTO conversations(id,workspace,document) SELECT printf('followup-%06d',n),'followup-workspace',
json_object('id',printf('followup-%06d',n),'workspaceId','followup-workspace','userId','owner','type','agent_session','title','性能审查会话样本','updatedAt','2026-11-14T00:00:00Z') FROM numbers`, count)
	if err != nil {
		t.Fatal(err)
	}
}
