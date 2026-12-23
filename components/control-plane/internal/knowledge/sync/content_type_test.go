package documentsync_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgesynctest"
)

type contentTypeProvider struct{ mediaType, revision string }

func (p *contentTypeProvider) ListDocuments(context.Context, documentsync.ListRequest) (documentsync.ProviderPage, error) {
	return documentsync.ProviderPage{Documents: []documentsync.ProviderDocument{{ExternalID: "document", Name: "Document", Path: "document", Revision: p.revision}}, Complete: true}, nil
}

func (p *contentTypeProvider) FetchDocument(context.Context, documentsync.FetchRequest) (documentsync.ProviderContent, error) {
	return documentsync.ProviderContent{Body: []byte("identical body"), MediaType: p.mediaType}, nil
}

func TestContentTypeChangePublishesSameBodyInMemory(t *testing.T) {
	checkContentTypeChange(t, knowledgesynctest.NewMemoryRepository())
}

func TestContentTypeChangePublishesAndReloadsSameBodyPostgres(t *testing.T) {
	repository, _ := taskPostgres(t, 2)
	checkContentTypeChange(t, repository)
}

func checkContentTypeChange(t *testing.T, repository documentsync.TaskRepository) {
	t.Helper()
	root := saveTaskRoot(t, repository, "task")
	provider := &contentTypeProvider{mediaType: "text/markdown", revision: "markdown"}
	importer := &fakeImporter{}
	coordinator, err := documentsync.NewCoordinator(repository, provider, importer, documentsync.CoordinatorOptions{WorkerID: "worker"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = coordinator.SyncRoot(t.Context(), root.ID); err != nil {
		t.Fatal(err)
	}
	markdown, err := repository.FindDocument(t.Context(), root.ConnectionID, root.TargetScope(), "document")
	if err != nil || markdown.ContentType != "text/markdown" {
		t.Fatalf("markdown=%#v %v", markdown, err)
	}
	provider.mediaType, provider.revision = "text/plain", "plain"
	run, err := coordinator.SyncRoot(t.Context(), root.ID)
	if err != nil || run.Counts()[documentsync.ItemUpdated] != 1 || importer.ImportCalls() != 2 {
		t.Fatalf("type update=%#v %v imports=%d", run, err, importer.ImportCalls())
	}
	plain, err := repository.FindDocument(t.Context(), root.ConnectionID, root.TargetScope(), "document")
	sum := sha256.Sum256([]byte("identical body"))
	if err != nil || plain.ContentType != "text/plain" || plain.ContentSHA256 != hex.EncodeToString(sum[:]) || plain.ContentSHA256 != markdown.ContentSHA256 {
		t.Fatalf("plain=%#v %v", plain, err)
	}
	documents, err := repository.ListDocuments(t.Context(), root.ID)
	if err != nil || len(documents) != 1 || documents[0].ContentType != "text/plain" {
		t.Fatalf("list documents=%#v %v", documents, err)
	}
	if importer.imports[0].IdempotencyKey == importer.imports[1].IdempotencyKey || importer.imports[1].MediaType != "text/plain" {
		t.Fatal("type update reused old import identity")
	}
	if _, err = coordinator.SyncRoot(t.Context(), root.ID); err != nil || importer.ImportCalls() != 2 {
		t.Fatalf("unchanged type republished: %v", err)
	}
	clearStoredContentType(t, repository, root.ID, plain)
	if _, err = coordinator.SyncRoot(t.Context(), root.ID); err != nil || importer.ImportCalls() != 3 {
		t.Fatalf("legacy unknown type was not imported: %v calls=%d", err, importer.ImportCalls())
	}
}

func clearStoredContentType(t *testing.T, repository documentsync.TaskRepository, rootID string, document documentsync.SourceDocument) {
	t.Helper()
	root, err := repository.GetRoot(t.Context(), rootID)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.AcquireLease(t.Context(), root.ID, "migration-fixture", time.Now().UTC(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	runs, err := repository.ListRecentRuns(t.Context(), root.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	document.ContentType = ""
	_, err = repository.Commit(t.Context(), documentsync.CommitRequest{Root: root, Documents: []documentsync.SourceDocument{document}, Run: runs[0], Expected: root.Revision, Lease: lease})
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.ReleaseLease(t.Context(), lease); err != nil {
		t.Fatal(err)
	}
}

func TestContentTypeUnknownRevisionUsesNewImportIdentity(t *testing.T) {
	repository := knowledgesynctest.NewMemoryRepository()
	root := saveTaskRoot(t, repository, "task")
	provider := &contentTypeProvider{mediaType: "text/markdown"}
	importer := &fakeImporter{}
	coordinator := testCoordinator(t, repository, provider, importer)
	if _, err := coordinator.SyncRoot(t.Context(), root.ID); err != nil {
		t.Fatal(err)
	}
	provider.mediaType = "text/plain"
	if _, err := coordinator.SyncRoot(t.Context(), root.ID); err != nil {
		t.Fatal(err)
	}
	if importer.ImportCalls() != 2 || importer.imports[0].IdempotencyKey == importer.imports[1].IdempotencyKey {
		t.Fatal("unknown provider revision suppressed media type update")
	}
}

func TestContentTypeMigrationAddsUnknownWithoutInventingValue(t *testing.T) {
	repository, pool := taskPostgres(t, 2)
	root := saveTaskRoot(t, repository, "task")
	provider := &contentTypeProvider{mediaType: "text/markdown", revision: "r1"}
	coordinator, err := documentsync.NewCoordinator(repository, provider, &fakeImporter{}, documentsync.CoordinatorOptions{WorkerID: "worker"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = coordinator.SyncRoot(t.Context(), root.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `ALTER TABLE document_sync_documents DROP COLUMN content_type`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = repository.Migrate(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	stored, err := repository.FindDocument(t.Context(), root.ConnectionID, root.TargetScope(), "document")
	if err != nil || stored.ContentType != "" || stored.ContentSHA256 == "" || stored.TargetDocumentID == "" {
		t.Fatalf("migration=%#v %v", stored, err)
	}
}
