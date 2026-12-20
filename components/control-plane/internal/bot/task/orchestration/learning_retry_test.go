package remotetask

import (
	"context"
	"errors"
	"testing"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
)

type learningRetryRepository struct {
	*memoryRecordRepository
	calls      int
	generation int
	key        string
}

func (r *learningRetryRepository) RetryFailedTaskMemoryContribution(_ context.Context, _ string, generation int, key string, _ time.Time) error {
	r.calls++
	r.generation, r.key = generation, key
	return nil
}

func TestTaskLearningRetryUsesCurrentGenerationAndRejectsOtherUser(t *testing.T) {
	record := persistedRecord{TaskID: "task-a", WorkspaceID: "workspace-a", ActiveExecutionGeneration: 2, Request: CreateRequest{CreatedByUserID: "owner-a"}}
	repository := &learningRetryRepository{memoryRecordRepository: newMemoryRecordRepository(record)}
	manager := &Manager{repository: repository}
	for _, scope := range []struct{ workspaceID, userID string }{{"workspace-a", "other-user"}, {"other-workspace", "owner-a"}} {
		if err := manager.RetryTaskLearning(t.Context(), scope.workspaceID, "task-a", scope.userID, "retry-a"); !errors.Is(err, taskcontract.ErrTaskNotFound) || repository.calls != 0 {
			t.Fatalf("cross-scope retry = %v, calls=%d", err, repository.calls)
		}
	}
	if err := manager.RetryTaskLearning(t.Context(), "workspace-a", "task-a", "owner-a", "retry-a"); err != nil || repository.calls != 1 || repository.generation != 2 || repository.key != "retry-a" {
		t.Fatalf("owner retry = %v, calls=%d generation=%d key=%q", err, repository.calls, repository.generation, repository.key)
	}
}
