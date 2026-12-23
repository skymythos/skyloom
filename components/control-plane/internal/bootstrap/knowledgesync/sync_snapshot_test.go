package knowledgesync

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

type knowledgeSyncSnapshotRepository struct {
	documentsync.TaskRepository
	rootID   string
	reads    atomic.Int32
	captured chan struct{}
	resume   chan struct{}
}

func (r *knowledgeSyncSnapshotRepository) GetRoot(ctx context.Context, id string) (documentsync.SourceRoot, error) {
	root, err := r.TaskRepository.GetRoot(ctx, id)
	if err != nil || id != r.rootID || r.reads.Add(1) != 1 {
		return root, err
	}
	close(r.captured)
	select {
	case <-ctx.Done():
		return documentsync.SourceRoot{}, ctx.Err()
	case <-r.resume:
		return root, nil
	}
}

func TestKnowledgeSyncRunKeepsConfirmedConfigurationAcrossConcurrentSave(t *testing.T) {
	t.Parallel()
	testKnowledgeSyncConfigurationRace(t, "manual", newKnowledgeSyncApplicationFixture(t))
}
func TestKnowledgeSyncSchedulerDoesNotCompleteOldEmptySnapshotAgainstNewConfiguration(t *testing.T) {
	t.Parallel()
	testKnowledgeSyncConfigurationRace(t, "scheduler-empty", newKnowledgeSyncApplicationFixture(t))
}
func TestKnowledgeSyncAPIImportRejectsConfigurationChangedBeforeCoordinatorRead(t *testing.T) {
	t.Parallel()
	testKnowledgeSyncConfigurationRace(t, "api", newKnowledgeSyncApplicationFixture(t))
}
func testKnowledgeSyncConfigurationRace(t *testing.T, operation string, f *knowledgeSyncApplicationFixture) {
	t.Helper()
	input := f.pullRequest("feishu")
	if operation == "api" {
		input = f.apiRequest()
	}
	task := f.save(t, input)
	if operation == "scheduler-empty" {
		f.tree.documents["wiki:root"] = nil
	}
	repository := &knowledgeSyncSnapshotRepository{TaskRepository: f.repository, rootID: task.ID, captured: make(chan struct{}), resume: make(chan struct{})}
	f.service.repository = repository
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		var err error
		switch operation {
		case "manual":
			_, err = f.service.Run(ctx, f.owner, knowledgeSyncTargetRequest{WorkspaceID: knowledgeSyncApplicationWorkspace, TaskID: task.ID, ExpectedRevision: task.Revision})
		case "scheduler-empty":
			_, err = f.service.SyncRoot(ctx, task.ID)
		case "api":
			_, err = f.service.Import(ctx, f.owner, knowledgeSyncImportRequest{WorkspaceID: knowledgeSyncApplicationWorkspace, TaskID: task.ID, ExternalDocumentID: "api-document", Title: "API document", Content: "# Old configuration", Path: "document.md"})
		}
		result <- err
	}()
	select {
	case <-repository.captured:
	case <-ctx.Done():
		t.Fatal("operation did not reach root snapshot boundary")
	}
	input.TaskID, input.ExpectedRevision, input.FolderPath = task.ID, task.Revision, "new-destination"
	if _, err := f.service.Save(ctx, f.owner, input); err != nil {
		close(repository.resume)
		t.Fatal(err)
	}
	close(repository.resume)
	select {
	case err := <-result:
		if !errors.Is(err, documentsync.ErrRevision) && !errors.Is(err, documentsync.ErrStopped) {
			t.Fatalf("unconfirmed configuration ran: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("configuration race did not terminate")
	}
	if len(f.tree.listed) != 0 || len(f.tree.fetched) != 0 || f.backend.stores != 0 || f.backend.publishes != 0 {
		t.Fatalf("stale snapshot reached source or knowledge: lists=%v fetches=%v stores=%d publishes=%d", f.tree.listed, f.tree.fetched, f.backend.stores, f.backend.publishes)
	}
	runs, err := f.repository.ListRuns(ctx, task.ID)
	if err != nil || len(runs) != 0 {
		t.Fatalf("unconfirmed snapshot recorded runs=%#v err=%v", runs, err)
	}
	current, err := f.repository.GetRoot(ctx, task.ID)
	if err != nil || current.Task.FolderPath != "new-destination" || current.LastSuccessAt != nil {
		t.Fatalf("new configuration polluted: %#v %v", current, err)
	}
}

func TestPostgresKnowledgeSyncSnapshotConcurrentSave(t *testing.T) {
	t.Parallel()
	for _, operation := range []string{"manual", "scheduler-empty", "api"} {
		t.Run(operation, func(t *testing.T) {
			pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(pool.Close)
			tasks, err := documentsync.NewPostgresRepository(pool)
			if err != nil {
				t.Fatal(err)
			}
			if err = tasks.Migrate(t.Context()); err != nil {
				t.Fatal(err)
			}
			bases, err := knowledge.NewPostgresRepository(pool)
			if err != nil {
				t.Fatal(err)
			}
			if err = bases.Migrate(t.Context()); err != nil {
				t.Fatal(err)
			}
			testKnowledgeSyncConfigurationRace(t, operation, newKnowledgeSyncApplicationFixtureWithRepositories(t, tasks, bases))
		})
	}
}
