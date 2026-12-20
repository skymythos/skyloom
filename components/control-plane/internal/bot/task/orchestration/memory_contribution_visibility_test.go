package remotetask

import (
	"context"
	"testing"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type contributionVisibilityRepository struct {
	*memoryRecordRepository
	reads int
}

func (r *contributionVisibilityRepository) GetTaskMemoryContributionStatus(_ context.Context, taskID string, generation int) (*MemoryContributionStatus, error) {
	r.reads++
	if taskID != "task-a" || generation != 1 {
		panic("unexpected status lookup")
	}
	return &MemoryContributionStatus{Status: "captured", Results: []taskcontract.MemoryContributionResult{{ID: "private", Title: "私人经验", Scope: "personal"}}}, nil
}

func TestSnapshotExposesLearningReceiptOnlyToTaskAuthor(t *testing.T) {
	record := persistedRecord{TaskID: "task-a", WorkspaceID: "workspace-a", SandboxID: "sandbox-a", Request: CreateRequest{CreatedByUserID: "author"}, ActiveExecutionGeneration: 1, Creation: CreationState{Status: CreationSucceeded}}
	repository := &contributionVisibilityRepository{memoryRecordRepository: newMemoryRecordRepository(record)}
	manager := &Manager{repository: repository, now: time.Now, records: map[string]persistedRecord{}, routes: map[string]*route{"task-a": {workspaceID: "workspace-a", archived: true, last: TaskSnapshot{TaskID: "task-a", WorkspaceID: "workspace-a", Status: TaskCompleted, ExecutionGeneration: 1}}}}
	for _, test := range []struct {
		name, user  string
		wantReceipt bool
	}{
		{"author", "author", true},
		{"other workspace member", "other", false},
		{"background", "", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			if test.user != "" {
				ctx = iam.WithPrincipal(ctx, iam.Principal{SubjectID: test.user, WorkspaceIDs: []string{"workspace-a"}})
			}
			before := repository.reads
			snapshot, err := manager.Snapshot(ctx, "workspace-a", "task-a")
			if err != nil {
				t.Fatal(err)
			}
			if snapshot.TaskID != "task-a" || (snapshot.MemoryContribution != nil) != test.wantReceipt {
				t.Fatalf("snapshot = %#v", snapshot)
			}
			if (repository.reads > before) != test.wantReceipt {
				t.Fatalf("receipt reads = %d", repository.reads-before)
			}
		})
	}
	page, err := manager.List(t.Context(), taskcontract.ListQuery{WorkspaceID: "workspace-a", Page: 1, Size: 100})
	if err != nil {
		t.Fatal(err)
	}
	snapshots := page.Tasks
	if len(snapshots) != 1 || snapshots[0].MemoryContribution != nil {
		t.Fatalf("list leaked learning receipt: %#v", snapshots)
	}
	subscription, err := manager.Subscribe(t.Context(), "workspace-a", "task-a", 0)
	if err != nil || len(subscription.Backlog) != 1 || subscription.Backlog[0].Snapshot == nil || subscription.Backlog[0].Snapshot.MemoryContribution != nil {
		t.Fatalf("event leaked learning receipt: %#v, %v", subscription.Backlog, err)
	}
}
