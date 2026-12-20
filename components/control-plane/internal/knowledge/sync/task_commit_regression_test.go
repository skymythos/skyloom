package documentsync_test

import (
	"context"
	"errors"
	"testing"
	"time"

	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgesynctest"
)

func TestTaskPostgresCommitRejectsSourceRebindingAtomically(t *testing.T) {
	repository, _ := taskPostgres(t, 2)
	first := saveTaskRoot(t, repository, "first")
	second := saveTaskRoot(t, repository, "second")
	now := time.Now().UTC()
	lease, err := repository.AcquireLease(t.Context(), first.ID, "worker", now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	document := documentsync.SourceDocument{ID: "document", ConnectionID: first.ConnectionID, Provider: first.Provider, TargetScope: first.TargetScope(), ExternalDocumentID: "external", Name: "Doc", State: documentsync.DocumentActive, UpdatedAt: now}
	run := documentsync.SyncRun{ID: "run", RootID: first.ID, Status: documentsync.RunRunning, StartedAt: now}
	first, err = repository.Commit(t.Context(), documentsync.CommitRequest{Root: first, Documents: []documentsync.SourceDocument{document}, Run: run, Expected: first.Revision, Lease: lease})
	if err != nil {
		t.Fatal(err)
	}
	secondLease, err := repository.AcquireLease(t.Context(), second.ID, "worker", now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"duplicate identity", "foreign membership", "run rebinding", "invalid root"} {
		t.Run(kind, func(t *testing.T) {
			request := documentsync.CommitRequest{Root: documentsync.CloneRoot(second), Run: documentsync.SyncRun{ID: "second-run", RootID: second.ID, Status: documentsync.RunRunning, StartedAt: now}, Expected: second.Revision, Lease: secondLease}
			switch kind {
			case "duplicate identity":
				copy := document
				copy.ID = "duplicate"
				request.Documents = []documentsync.SourceDocument{copy}
			case "foreign membership":
				request.Memberships = []documentsync.SourceMembership{{RootID: second.ID, DocumentID: "missing", Path: "doc", State: documentsync.MembershipActive, UpdatedAt: now}}
			case "run rebinding":
				request.Run.ID = run.ID
			case "invalid root":
				request.Root.Task.KnowledgeBaseID = ""
			}
			_, commitErr := repository.Commit(t.Context(), request)
			if !errors.Is(commitErr, documentsync.ErrInvalid) {
				t.Fatalf("unsafe commit=%v", commitErr)
			}
			current, getErr := repository.GetRoot(t.Context(), second.ID)
			if getErr != nil || current.Revision != second.Revision {
				t.Fatalf("failed commit changed root=%#v %v", current, getErr)
			}
		})
	}
	if err = repository.ReleaseLease(t.Context(), secondLease); err != nil {
		t.Fatal(err)
	}
	_, err = repository.Commit(t.Context(), documentsync.CommitRequest{Root: second, Run: documentsync.SyncRun{ID: "stale", RootID: second.ID, Status: documentsync.RunRunning, StartedAt: now}, Expected: second.Revision, Lease: secondLease})
	if !errors.Is(err, documentsync.ErrLeaseLost) {
		t.Fatalf("released lease committed=%v", err)
	}
}

func TestTaskStopsPreviousInterruptedRunBeforeNextScan(t *testing.T) {
	repository := knowledgesynctest.NewMemoryRepository()
	root := saveTaskRoot(t, repository, "task")
	now := time.Now().UTC()
	lease, err := repository.AcquireLease(t.Context(), root.ID, "previous", now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	previous := documentsync.SyncRun{ID: "previous", RootID: root.ID, Status: documentsync.RunRunning, StartedAt: now}
	_, err = repository.Commit(t.Context(), documentsync.CommitRequest{Root: root, Run: previous, Expected: root.Revision, Lease: lease})
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.ReleaseLease(t.Context(), lease); err != nil {
		t.Fatal(err)
	}
	provider := &fakeProvider{pages: map[string]documentsync.ProviderPage{"": {Complete: true}}}
	coordinator, err := documentsync.NewCoordinator(repository, provider, &fakeImporter{}, documentsync.CoordinatorOptions{WorkerID: "new"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = coordinator.SyncRoot(t.Context(), root.ID); err != nil {
		t.Fatal(err)
	}
	runs, err := repository.ListRuns(t.Context(), root.ID)
	if err != nil || len(runs) != 2 || runs[0].Status != documentsync.RunStopped || runs[1].Status != documentsync.RunSucceeded {
		t.Fatalf("runs=%#v %v", runs, err)
	}
}

func TestRootBarrierWaitCanBeCancelled(t *testing.T) {
	repository := knowledgesynctest.NewMemoryRepository()
	root := saveTaskRoot(t, repository, "task")
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- repository.WithRootWrite(t.Context(), root.ID, func(context.Context) error { close(entered); <-release; return nil })
	}()
	<-entered
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	err := repository.WithRootWrite(cancelled, root.ID, func(context.Context) error { t.Fatal("cancelled callback executed"); return nil })
	close(release)
	if result := <-done; result != nil {
		t.Fatal(result)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled wait=%v", err)
	}
}
