package knowledge_test

import (
	"context"
	"errors"
	"fmt"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newPagedService(t *testing.T, backend knowledge.Backend) (*knowledge.Service, *knowledgetest.MemoryRepository, knowledge.Principal, knowledge.KnowledgeBase) {
	t.Helper()
	repository := knowledgetest.NewMemoryRepository()
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: backend, Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	owner := knowledge.Principal{SubjectID: "owner", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-a"}, WorkspaceAdminIDs: []string{"workspace-a"}, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a", "workspace-b": "org-a"}}
	if _, err = service.ConfigureOrganizationRuntime(t.Context(), knowledge.Principal{SubjectID: "system", SystemAdmin: true}, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-a", BaseURL: "https://lightrag.invalid", APIKey: "runtime"}); err != nil {
		t.Fatal(err)
	}
	base, err := service.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Scope: knowledge.KnowledgeScopeWorkspace, Name: "Paged"})
	if err != nil {
		t.Fatal(err)
	}
	return service, repository, owner, base
}

func grantPageViewer(t *testing.T, service *knowledge.Service, owner knowledge.Principal, base knowledge.KnowledgeBase) knowledge.Principal {
	t.Helper()
	viewer := knowledge.Principal{SubjectID: "viewer", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-b"}, WorkspaceOrganizations: map[string]string{"workspace-b": "org-a"}}
	if _, err := service.SaveGrant(t.Context(), owner, knowledge.SaveGrantRequest{KnowledgeBaseID: base.ID, GranteeType: knowledge.GranteeWorkspace, WorkspaceID: "workspace-b"}); err != nil {
		t.Fatal(err)
	}
	return viewer
}

func seedPublishedDocuments(t *testing.T, repository *knowledgetest.MemoryRepository, base knowledge.KnowledgeBase, owner knowledge.Principal, count int) {
	t.Helper()
	now := time.Now().UTC()
	for index := range count {
		documentID, revisionID := fmt.Sprintf("doc-%03d", index), fmt.Sprintf("rev-%03d", index)
		documentPath := fmt.Sprintf("docs/doc-%03d.md", index)
		repository.SetDocumentRaw(knowledge.Document{ID: documentID, KnowledgeBaseID: base.ID, Path: documentPath, Title: documentID, Kind: knowledge.DocumentKindDocument, SourceKind: knowledge.DocumentSourceManual, ContentType: "text/markdown", DraftRevision: 1, PublishedRevisionID: revisionID, CreatedBy: owner.SubjectID, CreatedAt: now, UpdatedBy: owner.SubjectID, UpdatedAt: now})
		repository.SetDocumentRevisionRaw(knowledge.DocumentRevision{ID: revisionID, DocumentID: documentID, RevisionNumber: 1, Path: documentPath, Title: documentID, Kind: knowledge.DocumentKindDocument, ContentType: "text/markdown", Status: "ready", PublishedBy: owner.SubjectID, CreatedAt: now})
	}
}

// A three-page read must reconcile only the returned documents instead of
// re-observing the whole library for every page.
func TestListWorkspaceDocumentsPageObservesOnlySelectedPage(t *testing.T) {
	backend := &progressTestBackend{documentWorkspaceTestBackend: newDocumentWorkspaceTestBackend(), observations: map[string]int{}, checkedAt: map[string]time.Time{}}
	backend.observedStatuses = map[string]string{}
	service, repository, owner, base := newPagedService(t, backend)
	viewer := grantPageViewer(t, service, owner, base)
	seedPublishedDocuments(t, repository, base, owner, 231)

	listed := 0
	for page, want := range []int{100, 100, 31} {
		values, total, err := service.ListWorkspaceDocumentsPage(t.Context(), viewer, base.ID, page+1, 100)
		if err != nil || total != 231 || len(values) != want {
			t.Fatalf("page %d = %d items total=%d err=%v, want %d items", page+1, len(values), total, err, want)
		}
		listed += len(values)
	}
	if listed != 231 {
		t.Fatalf("listed %d documents, want 231", listed)
	}
	observed := backend.totalObservations()
	if observed != 231 {
		t.Fatalf("observed %d document summaries, want 231 (one per document, not one per page)", observed)
	}
	t.Logf("231 documents over 3 pages issued %d index-status observations (not 693)", observed)
}

func TestListWorkspaceDocumentsPagePromotesFirstReadyVersion(t *testing.T) {
	f := newProgressFixture(t, knowledge.KnowledgeScopeWorkspace)
	document, revision := f.add(t, "ready")
	values, total, err := f.service.ListWorkspaceDocumentsPage(t.Context(), f.reader, f.base.ID, 1, 20)
	if err != nil || total != 1 || len(values) != 1 || values[0].ID != document.ID || values[0].PublishedRevisionID != revision.ID {
		t.Fatalf("first-ready page=%#v total=%d err=%v", values, total, err)
	}
	if observed := f.backend.countObservations(revision.ID); observed != 1 {
		t.Fatalf("first-ready revision observed %d times, want 1", observed)
	}
}

func TestGetMetadataSkipsDocumentsAndUpstream(t *testing.T) {
	f := newProgressFixture(t, knowledge.KnowledgeScopeWorkspace)
	f.add(t, "ready")
	if _, err := f.service.SaveGrant(t.Context(), f.owner, knowledge.SaveGrantRequest{KnowledgeBaseID: f.base.ID, GranteeType: knowledge.GranteeWorkspace, WorkspaceID: "other"}); err != nil {
		t.Fatal(err)
	}
	before := f.backend.totalObservations()
	detail, err := f.service.GetMetadata(t.Context(), f.reader, f.base.ID)
	if err != nil || detail.CanManage || detail.IndexProgress != nil || len(detail.Documents) != 0 {
		t.Fatalf("reader metadata=%#v err=%v", detail, err)
	}
	manager, err := f.service.GetMetadata(t.Context(), f.owner, f.base.ID)
	if err != nil || !manager.CanManage || manager.IndexProgress != nil || len(manager.Grants) == 0 {
		t.Fatalf("manager metadata=%#v err=%v", manager, err)
	}
	if _, err = f.service.GetMetadata(t.Context(), knowledge.Principal{SubjectID: "outsider"}, f.base.ID); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("unauthorized metadata err=%v, want ErrForbidden", err)
	}
	observed := f.backend.totalObservations()
	if observed != before || f.backend.reads != 0 {
		t.Fatalf("metadata observed %d upstream statuses (was %d) and read %d sources", observed, before, f.backend.reads)
	}
	t.Logf("metadata issued %d upstream index-status observations and %d source reads", observed, f.backend.reads)
}

type boundedObservationBackend struct {
	*progressTestBackend
	mu        sync.Mutex
	active    int
	maxActive int
}

func (b *boundedObservationBackend) GetDocumentRevisionStatus(ctx context.Context, target knowledge.BackendTarget, documentID, versionID string) (knowledge.BackendPublishedRevision, error) {
	b.mu.Lock()
	b.active++
	if b.active > b.maxActive {
		b.maxActive = b.active
	}
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.active--
		b.mu.Unlock()
	}()
	time.Sleep(time.Millisecond)
	return b.progressTestBackend.GetDocumentRevisionStatus(ctx, target, documentID, versionID)
}

func (b *boundedObservationBackend) maximumActive() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.maxActive
}

func TestIndexProgressObservationConcurrencyIsBounded(t *testing.T) {
	base := &progressTestBackend{documentWorkspaceTestBackend: newDocumentWorkspaceTestBackend(), observations: map[string]int{}, checkedAt: map[string]time.Time{}}
	base.observedStatuses = map[string]string{}
	backend := &boundedObservationBackend{progressTestBackend: base}
	service, repository, owner, kb := newPagedService(t, backend)
	seedPublishedDocuments(t, repository, kb, owner, 40)
	if _, err := service.GetDetail(t.Context(), owner, kb.ID); err != nil {
		t.Fatal(err)
	}
	if maximum := backend.maximumActive(); maximum < 2 || maximum > knowledge.KnowledgeObservationConcurrency {
		t.Fatalf("maximum concurrent observations = %d, want 2..%d", maximum, knowledge.KnowledgeObservationConcurrency)
	}
	if observed := base.totalObservations(); observed != 40 {
		t.Fatalf("observed %d documents, want 40", observed)
	}
}

type cancellingObservationBackend struct {
	*progressTestBackend
	cancel context.CancelFunc
	calls  atomic.Int32
}

func (b *cancellingObservationBackend) GetDocumentRevisionStatus(ctx context.Context, target knowledge.BackendTarget, documentID, versionID string) (knowledge.BackendPublishedRevision, error) {
	if b.calls.Add(1) == 5 {
		b.cancel()
	}
	if err := ctx.Err(); err != nil {
		return knowledge.BackendPublishedRevision{}, err
	}
	return b.progressTestBackend.GetDocumentRevisionStatus(ctx, target, documentID, versionID)
}

func TestListWorkspaceDocumentsPageStopsOnContextCancellation(t *testing.T) {
	base := &progressTestBackend{documentWorkspaceTestBackend: newDocumentWorkspaceTestBackend(), observations: map[string]int{}, checkedAt: map[string]time.Time{}}
	base.observedStatuses = map[string]string{}
	backend := &cancellingObservationBackend{progressTestBackend: base}
	service, repository, owner, kb := newPagedService(t, backend)
	seedPublishedDocuments(t, repository, kb, owner, 231)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	backend.cancel = cancel
	if _, _, err := service.ListWorkspaceDocumentsPage(ctx, owner, kb.ID, 1, 100); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled page err=%v, want context.Canceled", err)
	}
	if calls := backend.calls.Load(); calls >= 100 {
		t.Fatalf("continued %d observations after cancellation, want a bounded early stop", calls)
	}
}

func TestForEachBoundedReturnsFirstError(t *testing.T) {
	sentinel := errors.New("stop")
	if err := knowledge.ForEachBounded(t.Context(), 32, func(context.Context, int) error { return sentinel }); !errors.Is(err, sentinel) {
		t.Fatalf("bounded error=%v, want %v", err, sentinel)
	}
}

func TestListWorkspaceDocumentsPageValidatesAuthAndWindow(t *testing.T) {
	backend := &progressTestBackend{documentWorkspaceTestBackend: newDocumentWorkspaceTestBackend(), observations: map[string]int{}, checkedAt: map[string]time.Time{}}
	backend.observedStatuses = map[string]string{}
	service, repository, owner, base := newPagedService(t, backend)
	seedPublishedDocuments(t, repository, base, owner, 1)
	if _, _, err := service.ListWorkspaceDocumentsPage(t.Context(), knowledge.Principal{SubjectID: "outsider"}, base.ID, 1, 20); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("unauthorized page err=%v, want ErrForbidden", err)
	}
	for _, page := range []int{0, -1} {
		if _, _, err := service.ListWorkspaceDocumentsPage(t.Context(), owner, base.ID, page, 20); !errors.Is(err, knowledge.ErrInvalid) {
			t.Fatalf("page %d err=%v, want ErrInvalid", page, err)
		}
	}
	if _, _, err := service.ListWorkspaceDocumentsPage(t.Context(), owner, base.ID, 1, 0); !errors.Is(err, knowledge.ErrInvalid) {
		t.Fatalf("size 0 err=%v, want ErrInvalid", err)
	}
	for _, page := range []int{2, 3} {
		values, total, err := service.ListWorkspaceDocumentsPage(t.Context(), owner, base.ID, page, 1)
		if err != nil || total != 1 || len(values) != 0 {
			t.Fatalf("page %d values=%#v total=%d err=%v, want empty page with total 1", page, values, total, err)
		}
	}
}

func TestListWorkspaceDocumentsPageReaderFiltersNonReadyPublished(t *testing.T) {
	backend := &progressTestBackend{documentWorkspaceTestBackend: newDocumentWorkspaceTestBackend(), observations: map[string]int{}, checkedAt: map[string]time.Time{}}
	backend.observedStatuses = map[string]string{}
	service, repository, owner, base := newPagedService(t, backend)
	viewer := grantPageViewer(t, service, owner, base)
	now := time.Now().UTC()
	seed := func(document knowledge.Document, status string) {
		repository.SetDocumentRaw(document)
		if status != "" {
			repository.SetDocumentRevisionRaw(knowledge.DocumentRevision{ID: document.PublishedRevisionID, DocumentID: document.ID, RevisionNumber: 1, Path: document.Path, Title: document.Title, Kind: knowledge.DocumentKindDocument, ContentType: "text/markdown", Status: status, CreatedAt: now})
		}
	}
	seed(knowledge.Document{ID: "ready", KnowledgeBaseID: base.ID, Path: "a-ready.md", Title: "Ready", Kind: knowledge.DocumentKindDocument, ContentType: "text/markdown", PublishedRevisionID: "rev-ready", CreatedAt: now}, "ready")
	seed(knowledge.Document{ID: "indexing", KnowledgeBaseID: base.ID, Path: "b-indexing.md", Title: "Indexing", Kind: knowledge.DocumentKindDocument, ContentType: "text/markdown", PublishedRevisionID: "rev-indexing", CreatedAt: now}, "indexing")
	seed(knowledge.Document{ID: "missing", KnowledgeBaseID: base.ID, Path: "c-missing.md", Title: "Missing", Kind: knowledge.DocumentKindDocument, ContentType: "text/markdown", PublishedRevisionID: "rev-missing", CreatedAt: now}, "")
	seed(knowledge.Document{ID: "draft", KnowledgeBaseID: base.ID, Path: "d-draft.md", Title: "Draft", Kind: knowledge.DocumentKindDocument, ContentType: "text/markdown", CreatedAt: now}, "")
	values, total, err := service.ListWorkspaceDocumentsPage(t.Context(), viewer, base.ID, 1, 20)
	if !errors.Is(err, knowledge.ErrNotFound) {
		t.Fatalf("missing revision err=%v", err)
	}
	repository.DeleteDocumentRaw("missing")
	values, total, err = service.ListWorkspaceDocumentsPage(t.Context(), viewer, base.ID, 1, 20)
	if err != nil || total != 3 || len(values) != 3 {
		t.Fatalf("reader page=%#v total=%d err=%v", values, total, err)
	}
}

type pageErrorRepository struct {
	knowledge.Repository
	listErr      error
	revisionsErr error
	revisionErr  error
}

func (r pageErrorRepository) ListWorkspaceDocuments(ctx context.Context, knowledgeBaseID string) ([]knowledge.Document, error) {
	if r.listErr != nil {
		return nil, r.listErr
	}
	return r.Repository.ListWorkspaceDocuments(ctx, knowledgeBaseID)
}

func (r pageErrorRepository) ListPublishedDocumentRevisions(ctx context.Context, knowledgeBaseID string) (map[string]knowledge.DocumentRevision, error) {
	if r.revisionsErr != nil {
		return nil, r.revisionsErr
	}
	return r.Repository.ListPublishedDocumentRevisions(ctx, knowledgeBaseID)
}

func (r pageErrorRepository) GetDocumentRevision(ctx context.Context, id string) (knowledge.DocumentRevision, error) {
	if r.revisionErr != nil {
		return knowledge.DocumentRevision{}, r.revisionErr
	}
	return r.Repository.GetDocumentRevision(ctx, id)
}

func TestListWorkspaceDocumentsPagePropagatesMetadataErrors(t *testing.T) {
	sentinel := errors.New("metadata unavailable")
	backend := &progressTestBackend{documentWorkspaceTestBackend: newDocumentWorkspaceTestBackend(), observations: map[string]int{}, checkedAt: map[string]time.Time{}}
	backend.observedStatuses = map[string]string{}
	service, repository, owner, base := newPagedService(t, backend)
	viewer := grantPageViewer(t, service, owner, base)
	seedPublishedDocuments(t, repository, base, owner, 1)
	knowledge.SetRepository(service, pageErrorRepository{Repository: repository, listErr: sentinel})
	if _, _, err := service.ListWorkspaceDocumentsPage(t.Context(), owner, base.ID, 1, 20); !errors.Is(err, sentinel) {
		t.Fatalf("list error=%v, want %v", err, sentinel)
	}
	knowledge.SetRepository(service, pageErrorRepository{Repository: repository, revisionErr: sentinel})
	if _, _, err := service.ListWorkspaceDocumentsPage(t.Context(), viewer, base.ID, 1, 20); !errors.Is(err, sentinel) {
		t.Fatalf("summary error=%v, want %v", err, sentinel)
	}
}

func TestListWorkspaceDocumentsPageHonorsPreCancelledContext(t *testing.T) {
	backend := &progressTestBackend{documentWorkspaceTestBackend: newDocumentWorkspaceTestBackend(), observations: map[string]int{}, checkedAt: map[string]time.Time{}}
	backend.observedStatuses = map[string]string{}
	service, repository, owner, base := newPagedService(t, backend)
	viewer := grantPageViewer(t, service, owner, base)
	seedPublishedDocuments(t, repository, base, owner, 2)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := service.ListWorkspaceDocumentsPage(ctx, owner, base.ID, 1, 20); !errors.Is(err, context.Canceled) {
		t.Fatalf("manager pre-cancelled page err=%v, want context.Canceled", err)
	}
	if _, _, err := service.ListWorkspaceDocumentsPage(ctx, viewer, base.ID, 1, 20); !errors.Is(err, context.Canceled) {
		t.Fatalf("reader pre-cancelled page err=%v, want context.Canceled", err)
	}
}

func TestGetDetailPropagatesIndexProgressError(t *testing.T) {
	sentinel := errors.New("revision unavailable")
	backend := &progressTestBackend{documentWorkspaceTestBackend: newDocumentWorkspaceTestBackend(), observations: map[string]int{}, checkedAt: map[string]time.Time{}}
	backend.observedStatuses = map[string]string{}
	service, repository, owner, base := newPagedService(t, backend)
	seedPublishedDocuments(t, repository, base, owner, 1)
	knowledge.SetRepository(service, pageErrorRepository{Repository: repository, revisionErr: sentinel})
	if _, err := service.GetDetail(t.Context(), owner, base.ID); !errors.Is(err, sentinel) {
		t.Fatalf("detail err=%v, want %v", err, sentinel)
	}
}

type searchRevisionRepository struct {
	knowledge.Repository
	batchCalls, singleCalls int
	batchErr                error
	mutate                  func(map[string]knowledge.DocumentRevision)
}

func (r *searchRevisionRepository) ListPublishedDocumentRevisions(ctx context.Context, baseID string) (map[string]knowledge.DocumentRevision, error) {
	r.batchCalls++
	if r.batchErr != nil {
		return nil, r.batchErr
	}
	values, err := r.Repository.ListPublishedDocumentRevisions(ctx, baseID)
	if r.mutate != nil {
		r.mutate(values)
	}
	return values, err
}

func (r *searchRevisionRepository) GetDocumentRevision(ctx context.Context, id string) (knowledge.DocumentRevision, error) {
	r.singleCalls++
	return r.Repository.GetDocumentRevision(ctx, id)
}

func TestSearchPublishedRevisionsBatchAndFallback(t *testing.T) {
	backend := newDocumentWorkspaceTestBackend()
	service, repo, owner, base := newPagedService(t, backend)
	seedPublishedDocuments(t, repo, base, owner, 3)
	backend.searchHits = []knowledge.BackendSearchHit{
		{DocumentID: "doc-000", ChunkID: "current", Metadata: map[string]any{"indexVersion": "rev-000"}},
		{DocumentID: "doc-001", ChunkID: "old", Metadata: map[string]any{"indexVersion": "old"}},
		{DocumentID: "doc-002", ChunkID: "wrong-owner", Metadata: map[string]any{"indexVersion": "rev-002"}},
	}
	wrapped := &searchRevisionRepository{Repository: repo, mutate: func(values map[string]knowledge.DocumentRevision) {
		v := values["rev-002"]
		v.DocumentID = "other-doc"
		values["rev-002"] = v
	}}
	knowledge.SetRepository(service, wrapped)
	hits, err := service.SearchInBase(t.Context(), owner, base.ID, "query", 10)
	if err != nil || len(hits) != 1 || hits[0].ChunkID != "current" || wrapped.batchCalls != 1 || wrapped.singleCalls != 0 {
		t.Fatalf("batch hits=%+v err=%v batch=%d single=%d", hits, err, wrapped.batchCalls, wrapped.singleCalls)
	}
	wrapped.batchErr = errors.New("batch unavailable")
	hits, err = service.SearchInBase(t.Context(), owner, base.ID, "query", 10)
	if err != nil || len(hits) != 2 || wrapped.batchCalls != 2 || wrapped.singleCalls != 3 {
		t.Fatalf("fallback hits=%+v err=%v batch=%d single=%d", hits, err, wrapped.batchCalls, wrapped.singleCalls)
	}
}
