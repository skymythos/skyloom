package documentsync_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgesynctest"
)

func TestCoordinatorPaginatesPersistsCursorAndIsIdempotent(t *testing.T) {
	t.Parallel()
	repository := knowledgesynctest.NewMemoryRepository()
	root := saveTestRoot(t, repository, "root-a", "folder-a")
	provider := &fakeProvider{pages: map[string]documentsync.ProviderPage{
		"":       {Documents: []documentsync.ProviderDocument{{ExternalID: "doc-1", Name: "One", Path: "folder-a/one", Revision: "r1"}}, NextCursor: "page-2"},
		"page-2": {Documents: []documentsync.ProviderDocument{{ExternalID: "doc-2", Name: "Two", Path: "folder-a/two", Revision: "r1"}}, Checkpoint: "checkpoint-1", Complete: true},
	}}
	importer := &fakeImporter{}
	coordinator := testCoordinator(t, repository, provider, importer)

	run, err := coordinator.SyncRoot(t.Context(), root.ID)
	if err != nil || run.Status != documentsync.RunSucceeded || len(run.Items) != 2 {
		t.Fatalf("SyncRoot() = %#v, %v", run, err)
	}
	stored, _ := repository.GetRoot(t.Context(), root.ID)
	if stored.Cursor != "" || stored.Checkpoint != "checkpoint-1" || stored.LastSuccessAt == nil {
		t.Fatalf("root checkpoint = %#v", stored)
	}
	if got := importer.ImportCalls(); got != 2 {
		t.Fatalf("import calls = %d, want 2", got)
	}
	second, err := coordinator.SyncRoot(t.Context(), root.ID)
	if err != nil || second.Counts()[documentsync.ItemUnchanged] != 2 || importer.ImportCalls() != 2 {
		t.Fatalf("idempotent sync = %#v, %v; imports=%d", second, err, importer.ImportCalls())
	}
	if provider.Cursors()[0] != "" || provider.Cursors()[1] != "page-2" {
		t.Fatalf("provider cursors = %#v", provider.Cursors())
	}
}

func TestCoordinatorOverlappingRootsShareDocumentAndMoveMembership(t *testing.T) {
	t.Parallel()
	repository := knowledgesynctest.NewMemoryRepository()
	rootA := saveTestRoot(t, repository, "root-a", "folder")
	rootB := saveTestRoot(t, repository, "root-b", "folder/nested")
	provider := &fakeProvider{byRoot: map[string]documentsync.ProviderPage{
		rootA.ID: {Documents: []documentsync.ProviderDocument{{ExternalID: "shared", Name: "Shared", Path: "folder/nested/doc", Revision: "r1"}}, Complete: true},
		rootB.ID: {Documents: []documentsync.ProviderDocument{{ExternalID: "shared", Name: "Shared", Path: "folder/nested/doc", Revision: "r1"}}, Complete: true},
	}}
	importer := &fakeImporter{}
	coordinator := testCoordinator(t, repository, provider, importer)
	if _, err := coordinator.SyncRoot(t.Context(), rootA.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := coordinator.SyncRoot(t.Context(), rootB.ID); err != nil {
		t.Fatal(err)
	}
	if importer.ImportCalls() != 1 {
		t.Fatalf("overlapping roots imported %d times", importer.ImportCalls())
	}
	documents, _ := repository.ListDocuments(t.Context(), rootA.ID)
	if len(documents) != 1 {
		t.Fatalf("documents = %#v", documents)
	}
	memberships, _ := repository.ListDocumentMemberships(t.Context(), documents[0].ID)
	if len(memberships) != 2 {
		t.Fatalf("memberships = %#v", memberships)
	}

	provider.byRoot[rootB.ID] = documentsync.ProviderPage{Documents: []documentsync.ProviderDocument{{ExternalID: "shared", Name: "Shared", Path: "folder/nested/moved", Revision: "r1"}}, Complete: true}
	run, err := coordinator.SyncRoot(t.Context(), rootB.ID)
	if err != nil || run.Counts()[documentsync.ItemMoved] != 1 || importer.ImportCalls() != 1 {
		t.Fatalf("move sync = %#v, %v; imports=%d", run, err, importer.ImportCalls())
	}
}

func TestCoordinatorRequiresTwoCompleteScansAndHonorsOverlappingMembership(t *testing.T) {
	t.Parallel()
	repository := knowledgesynctest.NewMemoryRepository()
	rootA := saveTestRoot(t, repository, "root-a", "folder")
	rootB := saveTestRoot(t, repository, "root-b", "folder/nested")
	provider := &fakeProvider{byRoot: map[string]documentsync.ProviderPage{
		rootA.ID: {Documents: []documentsync.ProviderDocument{{ExternalID: "shared", Name: "Shared", Path: "folder/nested/doc", Revision: "r1"}}, Complete: true},
		rootB.ID: {Documents: []documentsync.ProviderDocument{{ExternalID: "shared", Name: "Shared", Path: "folder/nested/doc", Revision: "r1"}}, Complete: true},
	}}
	importer := &fakeImporter{}
	coordinator := testCoordinator(t, repository, provider, importer)
	_, _ = coordinator.SyncRoot(t.Context(), rootA.ID)
	_, _ = coordinator.SyncRoot(t.Context(), rootB.ID)

	provider.byRoot[rootA.ID] = documentsync.ProviderPage{Complete: true}
	first, err := coordinator.SyncRoot(t.Context(), rootA.ID)
	if err != nil || first.Counts()[documentsync.ItemQuarantined] != 1 || importer.ArchiveCalls() != 0 {
		t.Fatalf("first missing scan = %#v, %v; archives=%d", first, err, importer.ArchiveCalls())
	}
	second, err := coordinator.SyncRoot(t.Context(), rootA.ID)
	if err != nil || second.Counts()[documentsync.ItemArchived] != 1 || importer.ArchiveCalls() != 0 {
		t.Fatalf("second missing overlapping scan = %#v, %v; archives=%d", second, err, importer.ArchiveCalls())
	}
	documents, _ := repository.ListDocuments(t.Context(), rootB.ID)
	if documents[0].State != documentsync.DocumentActive {
		t.Fatalf("overlapping document state = %q", documents[0].State)
	}

	provider.byRoot[rootB.ID] = documentsync.ProviderPage{Complete: true}
	_, _ = coordinator.SyncRoot(t.Context(), rootB.ID)
	last, err := coordinator.SyncRoot(t.Context(), rootB.ID)
	if err != nil || last.Counts()[documentsync.ItemArchived] != 1 || importer.ArchiveCalls() != 1 {
		t.Fatalf("final archive = %#v, %v; archives=%d", last, err, importer.ArchiveCalls())
	}
}

func TestCoordinatorDoesNotInferMissingFromIncompleteScan(t *testing.T) {
	t.Parallel()
	repository := knowledgesynctest.NewMemoryRepository()
	root := saveTestRoot(t, repository, "root-a", "folder")
	provider := &fakeProvider{pages: map[string]documentsync.ProviderPage{"": {Documents: []documentsync.ProviderDocument{{ExternalID: "doc", Name: "Doc", Path: "folder/doc", Revision: "r1"}}, Complete: true}}}
	coordinator := testCoordinator(t, repository, provider, &fakeImporter{})
	_, _ = coordinator.SyncRoot(t.Context(), root.ID)
	provider.pages = map[string]documentsync.ProviderPage{"": {NextCursor: "later"}, "later": {}}
	_, err := coordinator.SyncRoot(t.Context(), root.ID)
	if !errors.Is(err, documentsync.ErrInvalid) {
		t.Fatalf("incomplete scan error = %v", err)
	}
	memberships, _ := repository.ListRootMemberships(t.Context(), root.ID)
	if memberships[0].State != documentsync.MembershipActive || memberships[0].MissingFullScans != 0 {
		t.Fatalf("membership changed after incomplete scan: %#v", memberships[0])
	}
}

func TestCoordinatorPersistsAuthorizationFailure(t *testing.T) {
	t.Parallel()
	repository := knowledgesynctest.NewMemoryRepository()
	root := saveTestRoot(t, repository, "root-a", "folder")
	coordinator := testCoordinator(t, repository, &fakeProvider{err: documentsync.ErrAuthorization}, &fakeImporter{})
	run, err := coordinator.SyncRoot(t.Context(), root.ID)
	if !errors.Is(err, documentsync.ErrAuthorization) || run.Status != documentsync.RunAuthorizationFailed {
		t.Fatalf("authorization sync = %#v, %v", run, err)
	}
	stored, _ := repository.GetRoot(t.Context(), root.ID)
	if stored.Status != documentsync.RootAuthorizationFailed || stored.LastError == "" {
		t.Fatalf("root authorization state = %#v", stored)
	}
}

func TestCoordinatorResumesPersistedCursorWithoutQuarantiningEarlierPages(t *testing.T) {
	t.Parallel()
	repository := knowledgesynctest.NewMemoryRepository()
	root := saveTestRoot(t, repository, "root-a", "folder")
	provider := &resumeProvider{}
	coordinator := testCoordinator(t, repository, provider, &fakeImporter{})
	first, err := coordinator.SyncRoot(t.Context(), root.ID)
	if err == nil || first.Status != documentsync.RunFailed {
		t.Fatalf("first interrupted scan = %#v, %v", first, err)
	}
	stored, _ := repository.GetRoot(t.Context(), root.ID)
	if stored.Cursor != "second" || stored.ScanRunID != first.ID {
		t.Fatalf("resume state = %#v", stored)
	}
	second, err := coordinator.SyncRoot(t.Context(), root.ID)
	if err != nil || second.ID != first.ID || second.Status != documentsync.RunSucceeded || second.Counts()[documentsync.ItemQuarantined] != 0 {
		t.Fatalf("resumed scan = %#v, %v", second, err)
	}
	memberships, _ := repository.ListRootMemberships(t.Context(), root.ID)
	if len(memberships) != 2 || memberships[0].State != documentsync.MembershipActive || memberships[1].State != documentsync.MembershipActive {
		t.Fatalf("resumed memberships = %#v", memberships)
	}
}

func TestCoordinatorIsolatesDocumentFailureAndRetriesIt(t *testing.T) {
	t.Parallel()
	repository := knowledgesynctest.NewMemoryRepository()
	root := saveTestRoot(t, repository, "root-a", "folder")
	provider := &fakeProvider{pages: map[string]documentsync.ProviderPage{"": {Documents: []documentsync.ProviderDocument{
		{ExternalID: "bad", Name: "Bad", Path: "folder/bad", Revision: "r1"},
		{ExternalID: "good", Name: "Good", Path: "folder/good", Revision: "r1"},
	}, Complete: true}}}
	importer := &fakeImporter{failExternal: map[string]error{"bad": errors.New("invalid document")}}
	coordinator := testCoordinator(t, repository, provider, importer)
	first, err := coordinator.SyncRoot(t.Context(), root.ID)
	if err != nil || first.Status != documentsync.RunPartial || first.Counts()[documentsync.ItemFailed] != 1 || first.Counts()[documentsync.ItemImported] != 1 {
		t.Fatalf("isolated sync = %#v, %v", first, err)
	}
	delete(importer.failExternal, "bad")
	second, err := coordinator.SyncRoot(t.Context(), root.ID)
	if err != nil || second.Status != documentsync.RunSucceeded || second.Counts()[documentsync.ItemUpdated] != 1 || second.Counts()[documentsync.ItemUnchanged] != 1 {
		t.Fatalf("retry sync = %#v, %v", second, err)
	}
}

func TestRepositoryLeaseExcludesOtherOwnersAndCanBeReclaimedAfterExpiry(t *testing.T) {
	t.Parallel()
	repository := knowledgesynctest.NewMemoryRepository()
	root := saveTestRoot(t, repository, "root-a", "folder")
	now := time.Date(2026, 9, 4, 1, 0, 0, 0, time.UTC)
	lease, err := repository.AcquireLease(t.Context(), root.ID, "worker-a", now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repository.AcquireLease(t.Context(), root.ID, "worker-b", now.Add(time.Second), time.Minute); !errors.Is(err, documentsync.ErrLeaseHeld) {
		t.Fatalf("competing lease error = %v", err)
	}
	if err := repository.ReleaseLease(t.Context(), documentsync.Lease{RootID: root.ID, Owner: "worker-a", Token: "wrong"}); !errors.Is(err, documentsync.ErrLeaseLost) {
		t.Fatalf("wrong release error = %v", err)
	}
	reclaimed, err := repository.AcquireLease(t.Context(), root.ID, "worker-b", now.Add(2*time.Minute), time.Minute)
	if err != nil || reclaimed.Token == lease.Token {
		t.Fatalf("reclaimed lease = %#v, %v", reclaimed, err)
	}
}

func saveTestRoot(t *testing.T, repository documentsync.Repository, id, externalRoot string) documentsync.SourceRoot {
	t.Helper()
	root, err := repository.SaveRoot(t.Context(), documentsync.SourceRoot{ID: id, ConnectionID: "connection-a", Provider: "lark", WorkspaceID: "workspace-a", ProjectID: "project-a", ExternalRootID: externalRoot, PollInterval: 15 * time.Minute, Status: documentsync.RootActive}, 0)
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func testCoordinator(t *testing.T, repository documentsync.Repository, provider documentsync.Provider, importer documentsync.Importer) *documentsync.Coordinator {
	t.Helper()
	now := time.Date(2026, 9, 4, 1, 2, 3, 0, time.UTC)
	coordinator, err := documentsync.NewCoordinator(repository, provider, importer, documentsync.CoordinatorOptions{WorkerID: "worker-test", LeaseDuration: time.Minute, Now: func() time.Time { return now }, NewID: sequenceIDs()})
	if err != nil {
		t.Fatal(err)
	}
	return coordinator
}

func sequenceIDs() func(string) string {
	var mu sync.Mutex
	n := 0
	return func(prefix string) string {
		mu.Lock()
		defer mu.Unlock()
		n++
		return prefix + "-test-" + string(rune('0'+n))
	}
}

type fakeProvider struct {
	mu      sync.Mutex
	pages   map[string]documentsync.ProviderPage
	byRoot  map[string]documentsync.ProviderPage
	err     error
	cursors []string
}

func cloneProviderPage(value documentsync.ProviderPage) documentsync.ProviderPage {
	value.Documents = append([]documentsync.ProviderDocument(nil), value.Documents...)
	return value
}

func (p *fakeProvider) ListDocuments(_ context.Context, request documentsync.ListRequest) (documentsync.ProviderPage, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cursors = append(p.cursors, request.Cursor)
	if p.err != nil {
		return documentsync.ProviderPage{}, p.err
	}
	if p.byRoot != nil {
		return cloneProviderPage(p.byRoot[request.Root.ID]), nil
	}
	return cloneProviderPage(p.pages[request.Cursor]), nil
}

func (p *fakeProvider) FetchDocument(_ context.Context, request documentsync.FetchRequest) (documentsync.ProviderContent, error) {
	return documentsync.ProviderContent{Body: []byte("# " + request.Document.Name), MediaType: "text/markdown"}, nil
}

func (p *fakeProvider) Cursors() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.cursors...)
}

type fakeImporter struct {
	mu           sync.Mutex
	imports      []documentsync.ImportRequest
	archives     []documentsync.ArchiveRequest
	failExternal map[string]error
}

func (i *fakeImporter) Import(_ context.Context, request documentsync.ImportRequest) (documentsync.ImportResult, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.imports = append(i.imports, request)
	if err := i.failExternal[request.ExternalDocumentID]; err != nil {
		return documentsync.ImportResult{}, err
	}
	return documentsync.ImportResult{TargetDocumentID: "knowledge-" + request.ExternalDocumentID, TargetRevision: uint64(len(i.imports))}, nil
}

func (i *fakeImporter) Archive(_ context.Context, request documentsync.ArchiveRequest) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.archives = append(i.archives, request)
	return nil
}

func (i *fakeImporter) ImportCalls() int  { i.mu.Lock(); defer i.mu.Unlock(); return len(i.imports) }
func (i *fakeImporter) ArchiveCalls() int { i.mu.Lock(); defer i.mu.Unlock(); return len(i.archives) }

type resumeProvider struct {
	mu     sync.Mutex
	failed bool
}

func (p *resumeProvider) ListDocuments(_ context.Context, request documentsync.ListRequest) (documentsync.ProviderPage, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if request.Cursor == "" {
		return documentsync.ProviderPage{Documents: []documentsync.ProviderDocument{{ExternalID: "doc-1", Name: "One", Path: "folder/one", Revision: "r1"}}, NextCursor: "second"}, nil
	}
	if !p.failed {
		p.failed = true
		return documentsync.ProviderPage{}, errors.New("temporary provider failure")
	}
	return documentsync.ProviderPage{Documents: []documentsync.ProviderDocument{{ExternalID: "doc-2", Name: "Two", Path: "folder/two", Revision: "r1"}}, Checkpoint: "complete", Complete: true}, nil
}

func (*resumeProvider) FetchDocument(_ context.Context, request documentsync.FetchRequest) (documentsync.ProviderContent, error) {
	return documentsync.ProviderContent{Body: []byte(request.Document.ExternalID), MediaType: "text/plain"}, nil
}
