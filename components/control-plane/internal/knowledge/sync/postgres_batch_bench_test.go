package documentsync

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type fakeBatchResults struct {
	count int
	idx   int
}

func (r *fakeBatchResults) Exec() (pgconn.CommandTag, error) {
	if r.idx >= r.count {
		return pgconn.CommandTag{}, pgx.ErrNoRows
	}
	r.idx++
	return pgconn.NewCommandTag("INSERT 0 1"), nil
}

func (r *fakeBatchResults) Query() (pgx.Rows, error) { return nil, nil }
func (r *fakeBatchResults) QueryRow() pgx.Row        { return nil }
func (r *fakeBatchResults) Close() error             { return nil }

type mockRTTTx struct {
	pgx.Tx
	rtt        time.Duration
	roundTrips atomic.Int64
}

func (m *mockRTTTx) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	m.roundTrips.Add(1)
	if m.rtt > 0 {
		time.Sleep(m.rtt)
	}
	return pgconn.NewCommandTag("INSERT 0 1"), nil
}

func (m *mockRTTTx) SendBatch(_ context.Context, b *pgx.Batch) pgx.BatchResults {
	m.roundTrips.Add(1)
	if m.rtt > 0 {
		time.Sleep(m.rtt)
	}
	return &fakeBatchResults{count: b.Len()}
}

func TestWriteSourceDocumentsMembershipsItems(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	docs := make([]SourceDocument, 5)
	memberships := make([]SourceMembership, 5)
	items := make([]SyncItem, 5)
	for i := range 5 {
		docs[i] = SourceDocument{ID: "d", ConnectionID: "c", ProjectID: "p", Provider: "lark", ExternalDocumentID: "e", Name: "n", UpdatedAt: now}
		memberships[i] = SourceMembership{RootID: "r", DocumentID: "d", Path: "p", State: MembershipActive, UpdatedAt: now}
		items[i] = SyncItem{ExternalDocumentID: "e", DocumentID: "d", Path: "p", Status: ItemImported}
	}
	tx := &mockRTTTx{}
	if err := writeSourceDocuments(t.Context(), tx, docs); err != nil {
		t.Fatalf("writeSourceDocuments: %v", err)
	}
	if err := writeSourceMemberships(t.Context(), tx, memberships); err != nil {
		t.Fatalf("writeSourceMemberships: %v", err)
	}
	if err := writeSyncItems(t.Context(), tx, SyncRun{ID: "run", Items: items}); err != nil {
		t.Fatalf("writeSyncItems: %v", err)
	}
	if got := tx.roundTrips.Load(); got == 0 {
		t.Fatal("expected non-zero round trips")
	}
}

func BenchmarkWriteSourceDocuments50(b *testing.B) {
	now := time.Now().UTC()
	docs := make([]SourceDocument, 50)
	for i := range docs {
		docs[i] = SourceDocument{ID: "d", ConnectionID: "c", ProjectID: "p", Provider: "lark", ExternalDocumentID: "e", Name: "n", UpdatedAt: now}
	}
	tx := &mockRTTTx{rtt: 100 * time.Microsecond}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := writeSourceDocuments(b.Context(), tx, docs); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(tx.roundTrips.Load())/float64(b.N), "roundtrips/op")
}
