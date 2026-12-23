package remotetask

import (
	"context"
	"errors"
	"testing"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestTaskCLIAuthorizesStartedRunnerBeforeCreationReceipt(t *testing.T) {
	m, _, principal, record := composerManagerFixture(t)
	record.RuntimeGeneration, record.ActiveExecutionGeneration = 1, 1
	record.Creation.Status, record.Creation.Step = CreationRunning, CreationStartingExecution
	m.tokenKey = []byte("task-cli-test-signing-key-32-bytes")
	m.records[record.TaskID] = record
	m.repository = newMemoryRecordRepository(record)
	m.routes[record.TaskID].runner = nil // StartExecution 尚未返回，普通页面仍应显示 creating。
	m.authorizeCreation = func(ctx context.Context, _ CreateRequest) (context.Context, error) {
		return iam.WithPrincipal(ctx, principal), nil
	}
	r := &fakeRunner{snapshot: TaskSnapshot{TaskID: record.TaskID, WorkspaceID: record.WorkspaceID, Status: TaskRunning, RuntimeAvailable: true, RuntimeGeneration: record.RuntimeGeneration, ExecutionGeneration: record.ActiveExecutionGeneration, WorkNodes: []StageSnapshot{{ID: "code", Status: StageRunning, Attempt: 1}}}}
	m.dialRunnerAccess = func(_ sandbox.RunnerAccess, token string) (runnerport.Client, error) {
		if token != m.runnerToken(record.SandboxID) {
			t.Fatal("different Runner identity used")
		}
		return r, nil
	}
	scope := runnerv1.TaskCLIRequest{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID, WorkNodeID: "code", Attempt: 1, RuntimeGeneration: record.RuntimeGeneration, ExecutionGeneration: record.ActiveExecutionGeneration}
	bearer := m.runnerToken(record.SandboxID)
	if _, _, err := m.AuthorizeTaskCLI(t.Context(), bearer, scope); err != nil {
		t.Fatalf("durably started first attempt rejected: %v", err)
	}
	if snapshot, err := m.Snapshot(t.Context(), record.WorkspaceID, record.TaskID); err != nil || snapshot.Status != TaskCreating {
		t.Fatal("authorization prematurely completed creation", err)
	}
	for _, change := range []func(){
		func() { r.snapshot.TaskID = "another-task" },
		func() { r.snapshot.RuntimeGeneration++ },
		func() { r.snapshot.WorkNodes[0].Attempt++ },
		func() { r.snapshot.Status = TaskCompleted },
	} {
		original := r.snapshot.Clone()
		change()
		if _, _, err := m.AuthorizeTaskCLI(t.Context(), bearer, scope); err == nil {
			t.Fatal("mismatched or terminal execution authorized")
		}
		r.snapshot = original
	}
	r.snapshotErr = errors.New("runner unavailable")
	if _, _, err := m.AuthorizeTaskCLI(t.Context(), bearer, scope); err == nil {
		t.Fatal("unobservable execution authorized")
	}
	r.snapshotErr = nil
	m.dialRunnerAccess = func(sandbox.RunnerAccess, string) (runnerport.Client, error) { return nil, errors.New("unreachable") }
	if _, _, err := m.AuthorizeTaskCLI(t.Context(), bearer, scope); err == nil {
		t.Fatal("unreachable Runner authorized")
	}
	m.dialRunnerAccess = nil
	if _, _, err := m.AuthorizeTaskCLI(t.Context(), bearer, scope); err == nil {
		t.Fatal("missing Runner authorized")
	}
}
