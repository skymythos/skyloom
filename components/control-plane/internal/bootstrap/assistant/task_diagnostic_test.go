package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

const assistantClaudeStartupFailure = `claude ACP: {"code":-32603,"message":"Internal error","data":{"details":"Claude Code process exited with code 1. stderr: fusion-agent-bridge: EOF"}}
[session/create] sessionId=private-session phase=validate-cwd durationMs=0 totalMs=0
[session/create] sessionId=private-session phase=settings durationMs=11 totalMs=11
[session/create] sessionId=private-session phase=prepare-query durationMs=6 totalMs=17`

type assistantTaskReaderFixture struct {
	snapshot taskcontract.Snapshot
	report   observability.Report
	err      error
	read     bool
	budget   time.Duration
}

func (fixture *assistantTaskReaderFixture) Snapshot(_ context.Context, workspaceID, taskID string) (taskcontract.Snapshot, error) {
	if workspaceID != fixture.snapshot.WorkspaceID || taskID != fixture.snapshot.TaskID {
		return taskcontract.Snapshot{}, taskcontract.ErrTaskNotFound
	}
	return fixture.snapshot, nil
}

func (fixture *assistantTaskReaderFixture) Observability(ctx context.Context, workspaceID, taskID string) (observability.Report, error) {
	fixture.read = true
	if deadline, ok := ctx.Deadline(); ok {
		fixture.budget = time.Until(deadline)
	}
	if workspaceID != fixture.snapshot.WorkspaceID || taskID != fixture.snapshot.TaskID {
		return observability.Report{}, taskcontract.ErrTaskNotFound
	}
	return fixture.report, fixture.err
}

func assistantFailedTaskFixture() taskcontract.Snapshot {
	return taskcontract.Snapshot{
		WorkspaceID: "workspace-a", TaskID: "task-a", Title: "修复 Close Goroutine 泄露", Status: taskcontract.TaskFailed,
		ExecutionGeneration: 1, RuntimeAvailable: true,
		WorkNodes: []taskcontract.StageSnapshot{{ID: "fix-close", Title: "修复 Close", Status: taskcontract.StageFailed,
			Attempt: 4, Generation: 1, Failure: assistantClaudeStartupFailure,
			Attempts: []taskcontract.StageAttemptSnapshot{
				{Attempt: 1, Generation: 1, Status: taskcontract.StageFailed, Failure: "http 401"},
				{Attempt: 3, Generation: 1, Status: taskcontract.StageCompleted, Superseded: true},
				{Attempt: 2, Generation: 1, Status: taskcontract.StageFailed, Failure: "http 429"},
				{Attempt: 4, Generation: 1, Status: taskcontract.StageFailed, Failure: "old unknown failure"},
			}}, {ID: "publish", Status: taskcontract.StagePending}},
	}
}

func TestAssistantTaskFailureEvidenceReachesAuthorizedRuntimeTool(t *testing.T) {
	t.Parallel()
	fixture := &assistantTaskReaderFixture{snapshot: assistantFailedTaskFixture(), report: observability.Report{Overview: observability.Overview{
		Availability: observability.AvailabilityPartial, WorkNodes: []observability.StageRollup{{WorkNodeID: "fix-close", Attempt: 4, DurationMS: 233}},
	}}}
	query := &PageResourceQuery{Tasks: fixture}
	registration, err := workspaceagent.NewAssistantPageResourceQueryTool(query)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := workspaceagent.NewQueryToolRegistry(registration)
	if err != nil {
		t.Fatal(err)
	}
	authorizer, err := workspaceagent.NewWorkspaceQueryToolAuthorizer(workspaceagent.QueryToolRef{Name: workspaceagent.AssistantPageResourceToolName, Version: workspaceagent.AssistantPageResourceToolVersion})
	if err != nil {
		t.Fatal(err)
	}
	ctx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}})
	tools, err := registry.ResolveForTurn(ctx, authorizer, workspaceagent.QueryToolAuthorizationRequest{TurnID: "turn-a", WorkspaceID: "workspace-a"})
	if err != nil {
		t.Fatal(err)
	}
	runtimeTools, err := workspaceagent.ResolveTurnRuntimeTools(workspaceagent.TurnRuntimeTools{QueryTools: tools})
	if err != nil {
		t.Fatal(err)
	}
	output, err := runtimeTools[0].Execute(ctx, agentruntime.RuntimeToolCall{
		TurnID: "turn-a", WorkspaceID: "workspace-a", Name: workspaceagent.AssistantPageResourceToolName + "__v1", Arguments: json.RawMessage(`{"kind":"task","id":"task-a"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	assertAssistantTaskStartupEvidence(t, output, fixture.read)
}

func assertAssistantTaskStartupEvidence(t *testing.T, output []byte, observed bool) {
	t.Helper()
	var result workspaceagent.AssistantPageResourceDiagnostic
	if err := json.Unmarshal(output, &result); err != nil {
		t.Fatal(err)
	}
	if result.TaskDiagnosis == nil || !observed {
		t.Fatalf("task diagnosis or telemetry missing: %s", output)
	}
	diagnostic := result.TaskDiagnosis
	if diagnostic.WorkNodeCount != 2 || diagnostic.FailedWorkNodeCount != 1 || !diagnostic.Truncated || diagnostic.TelemetryAvailability != "partial" {
		t.Fatalf("diagnostic = %#v", diagnostic)
	}
	attempts := diagnostic.WorkNodes[0].Attempts
	if len(attempts) != 3 || attempts[0].Attempt != 4 || attempts[1].Attempt != 3 || attempts[2].Attempt != 2 || attempts[1].Failure != nil {
		t.Fatalf("recent attempts = %#v", attempts)
	}
	current := attempts[0]
	if current.Failure.Category != "agent_process_exit" || current.Failure.Phase != "session_create" || current.Failure.LastRecordedPhase != "prepare-query" {
		t.Fatalf("startup evidence = %#v", current.Failure)
	}
	if current.Telemetry == nil || current.Telemetry.DurationMS != 233 || len(diagnostic.Limitations) < 2 {
		t.Fatalf("telemetry and evidence boundary = %#v", diagnostic)
	}
	if strings.Contains(string(output), "private-session") || strings.Contains(string(output), "old unknown failure") {
		t.Fatalf("raw error leaked: %s", output)
	}
}

func TestAssistantTaskDiagnosticDoesNotMixExecutionGenerations(t *testing.T) {
	t.Parallel()
	fixture := &assistantTaskReaderFixture{snapshot: assistantFailedTaskFixture(), report: observability.Report{Overview: observability.Overview{
		Availability: observability.AvailabilityAvailable, WorkNodes: []observability.StageRollup{{WorkNodeID: "fix-close", Attempt: 4, ToolCalls: 15}},
	}}}
	fixture.snapshot.ExecutionGeneration = 2
	query := &PageResourceQuery{Tasks: fixture}
	result, err := query.taskDiagnostic(t.Context(), fixture.snapshot)
	if err != nil || result.WorkNodes[0].Attempts[0].Telemetry != nil || len(result.Limitations) < 2 {
		t.Fatalf("old execution telemetry was reused: %#v, %v", result, err)
	}
}

func TestAssistantTaskDiagnosticKeepsSnapshotWhenTelemetryFails(t *testing.T) {
	t.Parallel()
	fixture := &assistantTaskReaderFixture{snapshot: assistantFailedTaskFixture(), err: errors.New("postgres password=never-expose")}
	query := &PageResourceQuery{Tasks: fixture}
	result, err := query.taskDiagnostic(t.Context(), fixture.snapshot)
	if err != nil || result.TelemetryAvailability != "unavailable" || result.WorkNodes[0].Attempts[0].Telemetry != nil {
		t.Fatalf("failed telemetry became successful empty metrics: %#v, %v", result, err)
	}
	encoded, _ := json.Marshal(result)
	if strings.Contains(string(encoded), "never-expose") {
		t.Fatalf("dependency error leaked: %s", encoded)
	}
	if fixture.budget <= 0 || fixture.budget > 3*time.Second {
		t.Fatalf("telemetry did not receive its own bounded budget: %s", fixture.budget)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = query.taskDiagnostic(ctx, fixture.snapshot)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation = %v", err)
	}
}

func TestAssistantTaskDiagnosticSeparatesCreationAndHistoricalFailure(t *testing.T) {
	t.Parallel()
	snapshot := taskcontract.Snapshot{
		Status: taskcontract.TaskRunning, Creation: &taskcontract.CreationProgress{
			Status: taskcontract.CreationRetrying, Phase: taskcontract.CreationWaitingReady, Attempt: 2,
			Failure: &taskcontract.CreationFailure{Code: "secret-code", Message: "secret-message", Retryable: true},
		}, WorkNodes: []taskcontract.StageSnapshot{{ID: "fixed", Status: taskcontract.StageCompleted,
			Attempts: []taskcontract.StageAttemptSnapshot{{Status: taskcontract.StageFailed, Failure: "http 401"}}}},
	}
	result, err := (&PageResourceQuery{}).taskDiagnostic(t.Context(), snapshot)
	if err != nil || result.FailedWorkNodeCount != 0 || len(result.WorkNodes) != 0 || result.Creation == nil || !result.Creation.Retryable || result.Creation.Phase != "waiting_ready" {
		t.Fatalf("creation and historical failure = %#v, %v", result, err)
	}
	encoded, _ := json.Marshal(result)
	if strings.Contains(string(encoded), "secret-") {
		t.Fatalf("creation failure leaked: %s", encoded)
	}
}

func TestAssistantTaskEvidenceBoundsAndLeavesSnapshotUnchanged(t *testing.T) {
	t.Parallel()
	snapshot := assistantFailedTaskFixture()
	for range 5 {
		node := snapshot.WorkNodes[0].Clone()
		node.Title = strings.Repeat("中", 200)
		snapshot.WorkNodes = append(snapshot.WorkNodes, node)
	}
	before, _ := json.Marshal(snapshot)
	result, err := (&PageResourceQuery{}).taskDiagnostic(t.Context(), snapshot)
	if err != nil || len(result.WorkNodes) != 3 || result.FailedWorkNodeCount != 6 || !result.Truncated {
		t.Fatalf("bounds = %#v, %v", result, err)
	}
	after, _ := json.Marshal(snapshot)
	if string(before) != string(after) || len([]rune(result.WorkNodes[1].Title)) != 160 {
		t.Fatal("projection mutated snapshot or failed to bound title")
	}
	if got := assistantTaskLabel(" \xff中文 ", 1); got != "中" {
		t.Fatalf("UTF-8 label = %q", got)
	}
}

func TestAssistantTaskDiagnosticDoesNotReadOtherWorkspace(t *testing.T) {
	t.Parallel()
	fixture := &assistantTaskReaderFixture{snapshot: assistantFailedTaskFixture()}
	query := &PageResourceQuery{Tasks: fixture}
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-b"}}
	result, err := query.QueryAssistantPageResource(t.Context(), principal, workspaceagent.AssistantPageResourceQueryRequest{WorkspaceID: "workspace-b", Kind: "task", ID: "task-a"})
	if err != nil || result.Outcome != "not_found" || result.TaskDiagnosis != nil || fixture.read {
		t.Fatalf("foreign task diagnosis = %#v, %v", result, err)
	}
}
