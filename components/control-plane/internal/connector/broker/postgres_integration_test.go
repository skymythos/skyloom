package connectorbroker

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestPostgresSourceSnapshotFirstWriterWins(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository, _ := NewPostgresRepository(pool)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	taskID := "connector-broker-test-" + time.Now().UTC().Format("20060102150405.000000000")
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM connector_broker.source_snapshots WHERE task_id=$1`, taskID)
	})
	first := SourceSnapshot{TaskID: taskID, SourceID: "source-1", Provider: "lark", ConnectionID: "connection-1", GrantRevision: 1, ExternalDocumentID: "doc-1", CanonicalURL: "https://example.larkoffice.com/docx/doc-1", ExternalRevision: "v1", Title: "PRD", Markdown: "first", SHA256: "a7a3d70c66b69f5eaef2a6bda7f9b3e5f0f9976d951c8d91fe1a167a963e6d5f", ActorID: "user-1", FrozenAt: time.Now().UTC(), Revision: 1}
	stored, err := repository.CreateSnapshot(t.Context(), first)
	if err != nil {
		t.Fatal(err)
	}
	second := first
	second.Markdown = "second"
	storedAgain, err := repository.CreateSnapshot(t.Context(), second)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Markdown != "first" || storedAgain.Markdown != "first" {
		t.Fatalf("snapshots = %#v / %#v", stored, storedAgain)
	}
}
