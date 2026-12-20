package remotetask

import (
	"context"
	"testing"
	"time"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestManagerStartsRetentionForRequestScopedRuntime(t *testing.T) {
	t.Parallel()
	repository := newMemoryRecordRepository()
	manager, err := New(t.Context(), Config{
		AuthorizeCreation: allowTaskCreationForTest, ModelPolicies: allowTaskModelsForTest{},
		Provider: &fakeProvider{}, Repository: repository, RunnerTokenKey: []byte("0123456789abcdef0123456789abcdef"),
		ResolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			return llmgateway.ResolvedModel{}, nil
		},
		ResolveGit: func(context.Context, string, string, *gitconnector.Selection) (gitconnector.ResolvedCredential, error) {
			return gitconnector.ResolvedCredential{}, nil
		},
		ResolveTaskRuntimeForRequest: func(context.Context, CreateRequest) (RuntimeSelection, error) { return RuntimeSelection{}, nil },
		RetentionSweepInterval:       time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	expired := time.Now().Add(-time.Minute)
	record := persistedRecord{TaskID: "task-retained", WorkspaceID: "workspace-1", SandboxID: "sandbox-retained",
		Request:  testOwnedRequest(CreateRequest{Runtime: RuntimeSelection{MaxRetentionSeconds: 60}}),
		Creation: CreationState{Status: CreationSucceeded}, ActiveExecutionGeneration: 1, RetentionExecutionGeneration: 1, RetainUntil: &expired}
	record, err = repository.Create(t.Context(), record)
	if err != nil {
		t.Fatal(err)
	}
	terminal := testOwnedSnapshot(TaskSnapshot{TaskID: record.TaskID, WorkspaceID: record.WorkspaceID, Status: TaskCompleted, ExecutionGeneration: 1})
	manager.mu.Lock()
	manager.records[record.TaskID] = record
	manager.taskOrder = append(manager.taskOrder, record.TaskID)
	manager.routes[record.TaskID] = &route{workspaceID: record.WorkspaceID, sandbox: sandbox.Handle{TaskID: record.SandboxID}, runner: &fakeRunner{snapshot: terminal}, last: terminal}
	manager.mu.Unlock()
	testPollUntil(t, time.Second, time.Millisecond, func() bool {
		current, readErr := repository.record(record.TaskID)
		if readErr != nil {
			t.Fatal(readErr)
		}
		return current.SandboxDeleted && current.FinalSnapshot != nil && !current.FinalSnapshot.RuntimeAvailable
	}, func() {
		t.Fatal("request-scoped runtime did not automatically archive its expired sandbox")
	})
}
