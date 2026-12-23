package remotetask

import (
	"errors"
	"testing"
	"time"
)

func TestCancelTaskWithoutLiveRoute(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 13, 6, 0, 0, 0, time.UTC)

	t.Run("cancels creating task idempotently when route does not exist yet", func(t *testing.T) {
		repo := newMemoryRecordRepository(persistedRecord{
			TaskID:      "task-creating",
			WorkspaceID: "ws-1",
			Creation: CreationState{
				RunID:  "run-1",
				Status: CreationRunning,
				Step:   CreationProvisioning,
			},
		})
		manager := &Manager{
			repository: repo,
			routes:     map[string]*route{},
			records:    map[string]persistedRecord{},
			now:        func() time.Time { return now },
		}
		if err := manager.CancelTask(t.Context(), "ws-1", "task-creating", "user-1", "stop early"); err != nil {
			t.Fatalf("first CancelTask() err = %v", err)
		}
		saved, err := repo.Get(t.Context(), "task-creating")
		if err != nil {
			t.Fatalf("repo.Get() err = %v", err)
		}
		if got := cachedTaskSnapshot(saved).Status; got != TaskCanceled {
			t.Fatalf("status = %q, want %q", got, TaskCanceled)
		}
		if err := manager.CancelTask(t.Context(), "ws-1", "task-creating", "user-1", "stop again"); err != nil {
			t.Fatalf("idempotent CancelTask() err = %v", err)
		}
	})

	t.Run("cancels non-terminal task when sandbox route runner is unavailable", func(t *testing.T) {
		repo := newMemoryRecordRepository(persistedRecord{
			TaskID:                    "task-no-runner",
			WorkspaceID:               "ws-1",
			RuntimeGeneration:         1,
			ActiveExecutionGeneration: 1,
			Creation:                  CreationState{Status: CreationSucceeded, Step: CreationDone},
		})
		manager := &Manager{
			repository: repo,
			routes: map[string]*route{
				"task-no-runner": {workspaceID: "ws-1"},
			},
			records: map[string]persistedRecord{},
			now:     func() time.Time { return now },
		}
		if err := manager.CancelTask(t.Context(), "ws-1", "task-no-runner", "user-1", "sandbox gone"); err != nil {
			t.Fatalf("CancelTask() err = %v", err)
		}
		saved, err := repo.Get(t.Context(), "task-no-runner")
		if err != nil {
			t.Fatalf("repo.Get() err = %v", err)
		}
		if got := cachedTaskSnapshot(saved).Status; got != TaskCanceled {
			t.Fatalf("status = %q, want %q", got, TaskCanceled)
		}
	})

	t.Run("returns ErrStageNotRunning for already completed task", func(t *testing.T) {
		repo := newMemoryRecordRepository(persistedRecord{
			TaskID:                    "task-completed",
			WorkspaceID:               "ws-1",
			RuntimeGeneration:         1,
			ActiveExecutionGeneration: 1,
			Creation:                  CreationState{Status: CreationSucceeded, Step: CreationDone},
			FinalSnapshot:             &TaskSnapshot{TaskID: "task-completed", WorkspaceID: "ws-1", Status: TaskCompleted, ExecutionGeneration: 1, RuntimeGeneration: 1},
		})
		manager := &Manager{
			repository: repo,
			routes:     map[string]*route{},
			records:    map[string]persistedRecord{},
			now:        func() time.Time { return now },
		}
		if err := manager.CancelTask(t.Context(), "ws-1", "task-completed", "user-1", "too late"); !errors.Is(err, ErrStageNotRunning) {
			t.Fatalf("CancelTask() err = %v, want ErrStageNotRunning", err)
		}
	})
}
