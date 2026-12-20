package documentsync_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestNewPostgresRepositoryRejectsNilPool(t *testing.T) {
	t.Parallel()
	if _, err := documentsync.NewPostgresRepository(nil); !errors.Is(err, documentsync.ErrInvalid) {
		t.Fatalf("NewPostgresRepository(nil) error = %v", err)
	}
}

func TestPostgresRepositoryPersistsAggregateAndLeaseCAS(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository, err := documentsync.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}

	suffix := strings.ReplaceAll(time.Now().UTC().Format("150405.000000000"), ".", "")
	rootID, documentID := "document-sync-root-"+suffix, "document-sync-document-"+suffix
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM document_sync_roots WHERE id=$1`, rootID) })
	root, err := repository.SaveRoot(t.Context(), documentsync.SourceRoot{ID: rootID, ConnectionID: "connection-" + suffix, Provider: "lark", WorkspaceID: "workspace-" + suffix, ProjectID: "project-" + suffix, ExternalRootID: "folder", PollInterval: time.Minute, Status: documentsync.RootActive}, 0)
	if err != nil || root.Revision != 1 {
		t.Fatalf("SaveRoot() = %#v, %v", root, err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	lease, err := repository.AcquireLease(t.Context(), root.ID, "worker-a", now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repository.AcquireLease(t.Context(), root.ID, "worker-b", now, time.Minute); !errors.Is(err, documentsync.ErrLeaseHeld) {
		t.Fatalf("second lease error = %v", err)
	}
	document := documentsync.SourceDocument{ID: documentID, ConnectionID: root.ConnectionID, ProjectID: root.ProjectID, Provider: root.Provider, ExternalDocumentID: "external-doc", Name: "Doc", ExternalRevision: "r1", TargetDocumentID: "knowledge-doc", TargetRevision: 1, State: documentsync.DocumentActive, UpdatedAt: now}
	run := documentsync.SyncRun{ID: "run-1-" + suffix, RootID: root.ID, Status: documentsync.RunRunning, StartedAt: now, CursorAfter: "next", Items: []documentsync.SyncItem{{ExternalDocumentID: document.ExternalDocumentID, DocumentID: document.ID, Path: "folder/doc", Status: documentsync.ItemImported}}}
	membership := documentsync.SourceMembership{RootID: root.ID, DocumentID: document.ID, Path: "folder/doc", State: documentsync.MembershipActive, LastSeenRunID: run.ID, UpdatedAt: now}
	root.Cursor, root.ScanRunID = "next", run.ID
	root, err = repository.Commit(t.Context(), documentsync.CommitRequest{Root: root, Documents: []documentsync.SourceDocument{document}, Memberships: []documentsync.SourceMembership{membership}, Run: run, Expected: root.Revision, Lease: lease})
	if err != nil || root.Revision != 2 {
		t.Fatalf("Commit() = %#v, %v", root, err)
	}
	loaded, err := repository.FindDocument(t.Context(), root.ConnectionID, root.ProjectID, document.ExternalDocumentID)
	if err != nil || loaded.TargetDocumentID != document.TargetDocumentID {
		t.Fatalf("FindDocument() = %#v, %v", loaded, err)
	}
	memberships, err := repository.ListDocumentMemberships(t.Context(), document.ID)
	if err != nil || len(memberships) != 1 || memberships[0].LastSeenRunID != run.ID {
		t.Fatalf("memberships = %#v, %v", memberships, err)
	}
	runs, err := repository.ListRuns(t.Context(), root.ID)
	if err != nil || len(runs) != 1 || len(runs[0].Items) != 1 || runs[0].Status != documentsync.RunRunning {
		t.Fatalf("runs = %#v, %v", runs, err)
	}
	if _, err := repository.Commit(t.Context(), documentsync.CommitRequest{Root: root, Run: run, Expected: 1, Lease: lease}); !errors.Is(err, documentsync.ErrRevision) {
		t.Fatalf("stale commit error = %v", err)
	}
	if err := repository.ReleaseLease(t.Context(), lease); err != nil {
		t.Fatal(err)
	}
}
