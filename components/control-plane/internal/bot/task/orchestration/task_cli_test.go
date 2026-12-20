package remotetask

import (
	"context"
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func TestTaskCLIRechecksOwnerAndExecutionScope(t *testing.T) {
	m, _, principal, record := composerManagerFixture(t)
	record.Request.LarkConnectionID = "selected"
	record.RuntimeGeneration = 2
	record.ActiveExecutionGeneration = 3
	record.Creation.Status = CreationSucceeded
	m.tokenKey = []byte("task-cli-test-signing-key-32-bytes")
	m.records[record.TaskID] = record
	m.repository = newMemoryRecordRepository(record)
	runner := &fakeRunner{snapshot: TaskSnapshot{TaskID: record.TaskID, WorkspaceID: record.WorkspaceID, Status: TaskRunning, RuntimeAvailable: true, RuntimeGeneration: 2, ExecutionGeneration: 3, WorkNodes: []StageSnapshot{{ID: "code", Status: StageRunning, Attempt: 4}}}}
	m.routes[record.TaskID].runner = runner
	m.authorizeCreation = func(ctx context.Context, q CreateRequest) (context.Context, error) {
		if q.CreatedByUserID != principal.SubjectID {
			t.Fatal("creator replaced")
		}
		return iam.WithPrincipal(ctx, principal), nil
	}
	scope := runnerv1.TaskCLIRequest{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID, WorkNodeID: "code", Attempt: 4, RuntimeGeneration: 2, ExecutionGeneration: 3}
	bearer := m.runnerToken(record.SandboxID)
	record.Request.LarkConnectionID = ""
	m.repository = newMemoryRecordRepository(record)
	p, selected, err := m.AuthorizeTaskCLI(t.Context(), bearer, scope)
	if err != nil || p.SubjectID != principal.SubjectID || selected != "" {
		t.Fatalf("authorized execution rejected: %v", err)
	}
	for _, change := range []func(*runnerv1.TaskCLIRequest){func(s *runnerv1.TaskCLIRequest) { s.WorkspaceID = "other" }, func(s *runnerv1.TaskCLIRequest) { s.RuntimeGeneration-- }, func(s *runnerv1.TaskCLIRequest) { s.ExecutionGeneration-- }, func(s *runnerv1.TaskCLIRequest) { s.Attempt-- }, func(s *runnerv1.TaskCLIRequest) { s.WorkNodeID = "other" }} {
		stale := scope
		change(&stale)
		if _, _, err := m.AuthorizeTaskCLI(t.Context(), bearer, stale); err == nil {
			t.Fatal("stale or cross-workspace lease accepted")
		}
	}
	if _, _, err := m.AuthorizeTaskCLI(t.Context(), "other-runner", scope); err == nil {
		t.Fatal("other pod acquired lease")
	}
	denied := errors.New("membership revoked")
	m.authorizeCreation = func(context.Context, CreateRequest) (context.Context, error) { return nil, denied }
	if _, _, err := m.AuthorizeTaskCLI(t.Context(), bearer, scope); !errors.Is(err, denied) {
		t.Fatal("revocation not rechecked")
	}
	m.authorizeCreation = func(ctx context.Context, _ CreateRequest) (context.Context, error) {
		return iam.WithPrincipal(ctx, principal), nil
	}
	runner.snapshot.Status = TaskCompleted
	if validTaskCLIAttempt(runner.snapshot, scope) {
		t.Fatal("terminal task acquired lease")
	}
}

func TestTaskCLISelectionSurvivesSnapshotAndChangesIdempotency(t *testing.T) {
	record := validV1PersistedRecord()
	before, err := creationRequestSHA256(record.Request)
	if err != nil {
		t.Fatal(err)
	}
	record.Request.LarkConnectionID = "selected"
	after, err := creationRequestSHA256(record.Request)
	if err != nil || before == after {
		t.Fatal("CLI selection missing from idempotency")
	}
	if initialSnapshot(record).LarkConnectionID != "selected" {
		t.Fatal("rebuild lost selected connection")
	}
	m := Manager{taskCLIURL: "http://control/internal/task-cli"}
	if len(m.taskCLIEnvironment(record.Request)) != 2 || len(m.taskCLIEnvironment(CreateRequest{})) != 2 {
		t.Fatal("personal connection discovery bootstrap missing")
	}
}
