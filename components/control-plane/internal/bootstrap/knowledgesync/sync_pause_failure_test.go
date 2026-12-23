package knowledgesync

import (
	"context"
	"errors"
	"strings"
	"testing"

	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgesynctest"
)

type knowledgeSyncPauseFailureRepository struct {
	documentsync.TaskRepository
	err       error
	mutations int
}

func (r *knowledgeSyncPauseFailureRepository) MutateRoot(context.Context, string, func(documentsync.SourceRoot) (documentsync.SourceRoot, error)) (documentsync.SourceRoot, error) {
	r.mutations++
	return documentsync.SourceRoot{}, r.err
}

func TestKnowledgeSyncUnavailableTaskPreservesPauseWriteFailure(t *testing.T) {
	t.Parallel()
	service, repository, _, _, _ := knowledgeSyncQueryFixture(t)
	root := repository.roots[0]
	if _, err := repository.SaveCapability(t.Context(), documentsync.Capability{ConnectorID: "enterprise:org:feishu", DocumentSyncEnabled: false}, 1); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("database unavailable")
	failedRepository := &knowledgeSyncPauseFailureRepository{TaskRepository: repository, err: failure}
	service.repository = failedRepository
	err := service.runCurrent(t.Context(), root)
	if !errors.Is(err, errKnowledgeSyncSourceUnavailable) || !errors.Is(err, failure) || !strings.Contains(err.Error(), "persist synchronization pause") {
		t.Fatalf("source refusal and persistence failure must both survive: %v", err)
	}
	if failedRepository.mutations != 1 || root.Paused {
		t.Fatalf("mutations=%d paused=%v", failedRepository.mutations, root.Paused)
	}
}

func TestKnowledgeSyncPauseDoesNotOverwriteNewerConfiguration(t *testing.T) {
	t.Parallel()
	root := knowledgeSyncQueryRoot()
	repository := knowledgesynctest.NewMemoryRepository()
	saved, err := repository.SaveRoot(t.Context(), root, 0)
	if err != nil {
		t.Fatal(err)
	}
	current, err := repository.GetRoot(t.Context(), root.ID)
	if err != nil {
		t.Fatal(err)
	}
	current.Task.Name = "Another administrator's configuration"
	if _, err = repository.SaveRoot(t.Context(), current, current.Revision); err != nil {
		t.Fatal(err)
	}
	service := &SyncService{repository: repository}
	if err = service.pauseUnavailableTask(t.Context(), saved, errKnowledgeSyncSourceUnavailable); !errors.Is(err, documentsync.ErrRevision) {
		t.Fatalf("stale pause error=%v", err)
	}
	current, err = repository.GetRoot(t.Context(), root.ID)
	if err != nil || current.Paused || current.Task.Name != "Another administrator's configuration" {
		t.Fatalf("new configuration changed: root=%+v err=%v", current, err)
	}
}

func TestKnowledgeSyncUnrelatedFailureDoesNotAttemptPersistentPause(t *testing.T) {
	t.Parallel()
	repository := &knowledgeSyncPauseFailureRepository{err: errors.New("must not be used")}
	service := &SyncService{repository: repository}
	if err := service.pauseUnavailableTask(t.Context(), knowledgeSyncQueryRoot(), documentsync.ErrAuthorization); err != nil || repository.mutations != 0 {
		t.Fatalf("err=%v mutations=%d", err, repository.mutations)
	}
}
