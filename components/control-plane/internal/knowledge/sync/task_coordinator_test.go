package documentsync_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgesynctest"
)

func saveTaskRoot(t *testing.T, repository documentsync.Repository, id string) documentsync.SourceRoot {
	t.Helper()
	root, err := repository.SaveRoot(t.Context(), documentsync.SourceRoot{ID: id, ConnectionID: "connection-a", Provider: "lark", WorkspaceID: "workspace-a", ExternalRootID: "drive:folder", PollInterval: time.Minute, Status: documentsync.RootActive, Task: &documentsync.TaskConfig{Name: "Task", SourceType: "lark", ConnectorID: "enterprise:org:lark", OwnerUserID: "owner", KnowledgeBaseID: "kb", Frequency: "15", Selection: documentsync.Selection{Include: []string{"drive:folder"}}}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	return root
}

type changingContentProvider struct {
	page    documentsync.ProviderPage
	body    string
	fetches int
}

func (p *changingContentProvider) ListDocuments(context.Context, documentsync.ListRequest) (documentsync.ProviderPage, error) {
	return p.page, nil
}

func (p *changingContentProvider) FetchDocument(context.Context, documentsync.FetchRequest) (documentsync.ProviderContent, error) {
	p.fetches++
	return documentsync.ProviderContent{Body: []byte(p.body), MediaType: "text/markdown"}, nil
}

func TestTaskUnknownRevisionFetchesAndMetadataPublishes(t *testing.T) {
	repository := knowledgesynctest.NewMemoryRepository()
	root := saveTaskRoot(t, repository, "task")
	provider := &changingContentProvider{page: documentsync.ProviderPage{Documents: []documentsync.ProviderDocument{{ExternalID: "doc", Name: "Doc", Path: "folder/doc"}}, Complete: true}, body: "one"}
	importer := &fakeImporter{}
	coordinator := testCoordinator(t, repository, provider, importer)
	for range 2 {
		if _, err := coordinator.SyncRoot(t.Context(), root.ID); err != nil {
			t.Fatal(err)
		}
	}
	if provider.fetches != 2 || importer.ImportCalls() != 1 {
		t.Fatalf("unknown revision fetches=%d imports=%d", provider.fetches, importer.ImportCalls())
	}
	provider.body = "two"
	if _, err := coordinator.SyncRoot(t.Context(), root.ID); err != nil {
		t.Fatal(err)
	}
	provider.page.Documents[0].Name = "Renamed"
	provider.page.Documents[0].Path = "elsewhere/doc"
	if _, err := coordinator.SyncRoot(t.Context(), root.ID); err != nil {
		t.Fatal(err)
	}
	if importer.ImportCalls() != 3 {
		t.Fatalf("imports=%d", importer.ImportCalls())
	}
	request := importer.imports[2]
	if request.RootID != root.ID || request.KnowledgeBaseID != "kb" || request.ProjectID != "" || request.Path != "elsewhere/doc" {
		t.Fatalf("request=%#v", request)
	}
}

func TestTaskMissingQuarantinesAndIncrementalPreserves(t *testing.T) {
	repository := knowledgesynctest.NewMemoryRepository()
	root := saveTaskRoot(t, repository, "task")
	provider := &changingContentProvider{page: documentsync.ProviderPage{Documents: []documentsync.ProviderDocument{{ExternalID: "doc", Name: "Doc", Path: "doc", Revision: "r1"}}, Complete: true}, body: "body"}
	importer := &fakeImporter{}
	coordinator := testCoordinator(t, repository, provider, importer)
	if _, err := coordinator.SyncRoot(t.Context(), root.ID); err != nil {
		t.Fatal(err)
	}
	provider.page = documentsync.ProviderPage{Complete: true, Incremental: true}
	run, err := coordinator.SyncRoot(t.Context(), root.ID)
	if err != nil || run.Status != documentsync.RunSucceeded || len(run.Items) != 0 {
		t.Fatalf("incremental=%#v %v", run, err)
	}
	provider.page.Incremental = false
	for range 3 {
		run, err = coordinator.SyncRoot(t.Context(), root.ID)
		if err != nil || run.Status != documentsync.RunPartial || !run.HasFailures() {
			t.Fatalf("missing=%#v %v", run, err)
		}
	}
	documents, _ := repository.ListDocuments(t.Context(), root.ID)
	if importer.ArchiveCalls() != 0 || len(documents) != 1 || documents[0].State != documentsync.DocumentQuarantined {
		t.Fatalf("documents=%#v archives=%d", documents, importer.ArchiveCalls())
	}
	root, _ = repository.MutateRoot(t.Context(), root.ID, func(value documentsync.SourceRoot) (documentsync.SourceRoot, error) {
		value.ConnectionID = "different"
		value.Task.FolderPath = "new"
		return value, nil
	})
	run, err = coordinator.SyncRoot(t.Context(), root.ID)
	if err != nil || run.Status != documentsync.RunSucceeded || len(run.Items) != 0 {
		t.Fatalf("reconfigured=%#v %v", run, err)
	}
	if repository.DocumentCount() != 1 || repository.MembershipCount() != 1 {
		t.Fatal("historical source records were deleted")
	}
}

type blockingProvider struct {
	started chan struct{}
}

func (p *blockingProvider) ListDocuments(ctx context.Context, _ documentsync.ListRequest) (documentsync.ProviderPage, error) {
	close(p.started)
	<-ctx.Done()
	return documentsync.ProviderPage{}, ctx.Err()
}

func (*blockingProvider) FetchDocument(context.Context, documentsync.FetchRequest) (documentsync.ProviderContent, error) {
	panic("not called")
}

type renewalRepository struct {
	*knowledgesynctest.MemoryRepository
	renews atomic.Int32
}

func (r *renewalRepository) RenewLease(ctx context.Context, lease documentsync.Lease, now time.Time, duration time.Duration) (documentsync.Lease, error) {
	r.renews.Add(1)
	return r.MemoryRepository.RenewLease(ctx, lease, now, duration)
}

func TestTaskHeartbeatCancelsPausedProviderAndPersistsStopped(t *testing.T) {
	repository := &renewalRepository{MemoryRepository: knowledgesynctest.NewMemoryRepository()}
	root := saveTaskRoot(t, repository, "task")
	provider := &blockingProvider{started: make(chan struct{})}
	coordinator, err := documentsync.NewCoordinator(repository, provider, &fakeImporter{}, documentsync.CoordinatorOptions{WorkerID: "worker", LeaseDuration: time.Second, HeartbeatInterval: 5 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() { _, syncErr := coordinator.SyncRoot(t.Context(), root.ID); result <- syncErr }()
	<-provider.started
	runs, _ := repository.ListRecentRuns(t.Context(), root.ID, 1)
	if len(runs) != 1 || runs[0].Status != documentsync.RunRunning {
		t.Fatalf("not running: %#v", runs)
	}
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for repository.renews.Load() < 3 {
		select {
		case <-deadline.C:
			t.Fatal("no heartbeat renewal")
		case <-ticker.C:
		}
	}
	_, err = repository.MutateRoot(t.Context(), root.ID, func(value documentsync.SourceRoot) (documentsync.SourceRoot, error) {
		value.Paused = true
		return value, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case syncErr := <-result:
		if !errors.Is(syncErr, documentsync.ErrStopped) {
			t.Fatalf("stop=%v", syncErr)
		}
	case <-time.After(time.Second):
		t.Fatal("provider was not cancelled")
	}
	runs, _ = repository.ListRecentRuns(t.Context(), root.ID, 1)
	if len(runs) != 1 || runs[0].Status != documentsync.RunStopped {
		t.Fatalf("terminal=%#v", runs)
	}
	current, _ := repository.GetRoot(t.Context(), root.ID)
	if !current.Paused {
		t.Fatal("pause overwritten")
	}
}

func TestRootWritePauseWaitsAndNestedWriteDoesNotDeadlock(t *testing.T) {
	repository := knowledgesynctest.NewMemoryRepository()
	root := saveTaskRoot(t, repository, "task")
	entered, release, paused := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		_ = repository.WithRootWrite(t.Context(), root.ID, func(ctx context.Context) error {
			close(entered)
			<-release
			return repository.WithRootWrite(ctx, root.ID, func(context.Context) error { return nil })
		})
	}()
	<-entered
	go func() {
		_, err := repository.MutateRoot(t.Context(), root.ID, func(value documentsync.SourceRoot) (documentsync.SourceRoot, error) {
			value.Paused = true
			return value, nil
		})
		paused <- err
	}()
	select {
	case <-paused:
		t.Fatal("pause passed an active write")
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-paused:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("nested write deadlocked")
	}
}
