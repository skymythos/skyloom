package remotetask

import (
	"errors"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	executioncore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

func TestRetiredExecutionRejectsBeforeCreatingCloudResources(t *testing.T) {
	requests := []CreateRequest{
		{ExecutionTarget: taskcontract.ExecutionTarget{Kind: taskcontract.ExecutionLocalMachine, MachineID: "old-machine"}},
		{ModelSource: executionmanifest.ModelSourceLocalCLI},
	}
	for _, request := range requests {
		request.CreatedByUserID = "owner"
		request.WorkspaceID = "workspace"
		manager := &Manager{}
		if _, err := manager.createTaskPipeline(t.Context(), nil, persistedRecord{Request: request}); !errors.Is(err, executioncore.ErrTargetUnavailable) {
			t.Fatalf("pipeline err=%v", err)
		}
		if err := rejectRetiredLocalExecution(request); !errors.Is(err, executioncore.ErrTargetUnavailable) {
			t.Fatalf("prerequisite err=%v", err)
		}
	}
}

func TestRetiredTaskCannotCreateOrDeleteCloudResources(t *testing.T) {
	request := CreateRequest{ModelSource: executionmanifest.ModelSourceLocalCLI}
	manager := &Manager{}
	if _, err := manager.createTask(t.Context(), request); !errors.Is(err, executioncore.ErrTargetUnavailable) {
		t.Fatal(err)
	}
	if _, err := manager.checkCreationPrerequisites(t.Context(), request); !errors.Is(err, executioncore.ErrTargetUnavailable) {
		t.Fatal(err)
	}
	if _, _, err := manager.checkCreationModelCredential(t.Context(), request); !errors.Is(err, executioncore.ErrTargetUnavailable) {
		t.Fatal(err)
	}
	target := taskcontract.ExecutionTarget{Kind: taskcontract.ExecutionLocalMachine, MachineID: "old-machine"}
	if _, err := manager.createTask(t.Context(), CreateRequest{ExecutionTarget: target}); !errors.Is(err, executioncore.ErrTargetUnavailable) {
		t.Fatal(err)
	}
	record := persistedRecord{TaskID: "legacy-task", WorkspaceID: "workspace", Request: CreateRequest{ExecutionTarget: target}}
	repo := newMemoryRecordRepository(record)
	provider := &fakeProvider{}
	manager.repository, manager.provider = repo, provider
	if err := manager.Delete(t.Context(), record.WorkspaceID, record.TaskID); !errors.Is(err, executioncore.ErrTargetUnavailable) {
		t.Fatal(err)
	}
	if _, err := repo.Get(t.Context(), record.TaskID); err != nil || provider.deleteCount != 0 {
		t.Fatalf("record err=%v cloud delete count=%d", err, provider.deleteCount)
	}
}
