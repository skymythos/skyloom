package documentsync_test

import (
	"context"
	"errors"
	"testing"
	"time"

	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgesynctest"
)

type revokingProvider struct {
	revoke  func()
	fetches int
}

func (*revokingProvider) ListDocuments(context.Context, documentsync.ListRequest) (documentsync.ProviderPage, error) {
	return documentsync.ProviderPage{Documents: []documentsync.ProviderDocument{{ExternalID: "one", Name: "One", Path: "one", Revision: "r1"}, {ExternalID: "two", Name: "Two", Path: "two", Revision: "r1"}}, Complete: true}, nil
}

func (p *revokingProvider) FetchDocument(context.Context, documentsync.FetchRequest) (documentsync.ProviderContent, error) {
	p.fetches++
	p.revoke()
	return documentsync.ProviderContent{Body: []byte("body"), MediaType: "text/plain"}, nil
}

func TestTaskRechecksAuthorizationAfterContentFetch(t *testing.T) {
	repository := knowledgesynctest.NewMemoryRepository()
	root := saveTaskRoot(t, repository, "task")
	allowed := true
	provider := &revokingProvider{revoke: func() { allowed = false }}
	importer := &fakeImporter{}
	coordinator, err := documentsync.NewCoordinator(repository, provider, importer, documentsync.CoordinatorOptions{WorkerID: "worker", HeartbeatInterval: time.Hour, CheckCurrent: func(context.Context, documentsync.SourceRoot) error {
		if !allowed {
			return documentsync.ErrAuthorization
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	run, err := coordinator.SyncRoot(t.Context(), root.ID)
	if !errors.Is(err, documentsync.ErrAuthorization) || run.Status != documentsync.RunAuthorizationFailed || importer.ImportCalls() != 0 {
		t.Fatalf("run=%#v err=%v imports=%d", run, err, importer.ImportCalls())
	}
}

func TestTaskReconfigurationDuringFetchStopsOldTargetWrite(t *testing.T) {
	repository := knowledgesynctest.NewMemoryRepository()
	root := saveTaskRoot(t, repository, "task")
	provider := &revokingProvider{revoke: func() {
		_, err := repository.MutateRoot(t.Context(), root.ID, func(value documentsync.SourceRoot) (documentsync.SourceRoot, error) {
			value.Task.KnowledgeBaseID = "new-kb"
			return value, nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}}
	importer := &fakeImporter{}
	coordinator := testCoordinator(t, repository, provider, importer)
	run, err := coordinator.SyncRoot(t.Context(), root.ID)
	if !errors.Is(err, documentsync.ErrStopped) || run.Status != documentsync.RunStopped || importer.ImportCalls() != 0 {
		t.Fatalf("run=%#v err=%v imports=%d", run, err, importer.ImportCalls())
	}
	current, _ := repository.GetRoot(t.Context(), root.ID)
	if current.Task.KnowledgeBaseID != "new-kb" {
		t.Fatal("old configuration overwrote target")
	}
	runs, _ := repository.ListRecentRuns(t.Context(), root.ID, 1)
	if len(runs) != 1 || runs[0].Status != documentsync.RunStopped {
		t.Fatalf("runs=%#v", runs)
	}
}

func TestTaskTerminalRecorderCannotOverwriteNewLeaseOwner(t *testing.T) {
	repository := knowledgesynctest.NewMemoryRepository()
	root := saveTaskRoot(t, repository, "task")
	started := time.Now()
	lease, err := repository.AcquireLease(t.Context(), root.ID, "old", started, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	run := documentsync.SyncRun{ID: "run", RootID: root.ID, Status: documentsync.RunRunning, StartedAt: started}
	if _, err = repository.Commit(t.Context(), documentsync.CommitRequest{Root: root, Run: run, Expected: root.Revision, Lease: lease}); err != nil {
		t.Fatal(err)
	}
	if _, err = repository.AcquireLease(t.Context(), root.ID, "new", started.Add(2*time.Second), time.Second); err != nil {
		t.Fatal(err)
	}
	run.Status, run.FinishedAt = documentsync.RunStopped, started.Add(time.Second)
	if err = repository.RecordStoppedRun(t.Context(), run, lease); !errors.Is(err, documentsync.ErrLeaseLost) {
		t.Fatalf("stale terminal write=%v", err)
	}
	runs, _ := repository.ListRuns(t.Context(), root.ID)
	if runs[0].Status != documentsync.RunRunning {
		t.Fatal("stale worker changed new owner's run")
	}
}

func TestSchedulerSkipsNonPollingTasks(t *testing.T) {
	repository := knowledgesynctest.NewMemoryRepository()
	for _, id := range []string{"api", "manual", "deleted", "migration", "poll"} {
		root := saveTaskRoot(t, repository, id)
		_, err := repository.MutateRoot(t.Context(), root.ID, func(value documentsync.SourceRoot) (documentsync.SourceRoot, error) {
			switch id {
			case "api":
				value.Task.SourceType, value.Task.Frequency, value.Task.APISourceName = "api", "push", "business"
			case "manual":
				value.Task.Frequency = "manual"
			case "deleted":
				value.Task.Deleted = true
			case "migration":
				value.Task.MigrationRequired = true
			}
			return value, nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	syncer := &schedulerSyncer{cancelAfter: 1, cancel: cancel}
	scheduler, err := documentsync.NewScheduler(repository, syncer, documentsync.SchedulerOptions{Clock: &schedulerClock{now: time.Now()}, Backoff: documentsync.FixedBackoff{}, Jitter: documentsync.NoJitter{}})
	if err != nil {
		t.Fatal(err)
	}
	if err = scheduler.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if roots := syncer.Roots(); len(roots) != 1 || roots[0] != "poll" {
		t.Fatalf("polled=%v", roots)
	}
}
