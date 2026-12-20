package remotetask

import (
	"context"

	"errors"
	"testing"
	"time"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	observabilityruntest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/observabilityruntest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestRunnerTerminalStatesCloseServerlessObservabilityRunWithoutRetention(t *testing.T) {
	for _, status := range []TaskStatus{TaskCompleted, TaskFailed} {
		t.Run(string(status), func(t *testing.T) {
			now := time.Date(2026, time.August, 27, 9, 0, 0, 0, time.UTC)
			runs := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), func() time.Time { return now })
			record := persistedRecord{
				TaskID: "task-" + string(status), WorkspaceID: "workspace-a",
				Request:  CreateRequest{Title: "serverless", FlowID: "flow-a", FlowVersion: "1.0.0", RuntimeClass: "serverless", WorkloadID: "bot-a"},
				Creation: CreationState{Status: CreationSucceeded},
			}
			manager := &Manager{observabilityRuns: runs, now: func() time.Time { return now }, records: map[string]persistedRecord{record.TaskID: record}}
			if _, err := manager.ensureObservabilityRun(t.Context(), record); err != nil {
				t.Fatal(err)
			}
			now = now.Add(2 * time.Second)
			manager.observeTerminal(t.Context(), record.TaskID, sandbox.Handle{}, &fakeRunner{}, TaskSnapshot{TaskID: record.TaskID, WorkspaceID: record.WorkspaceID, Status: status})
			values, err := runs.List(t.Context(), record.WorkspaceID)
			if err != nil || len(values) != 1 || values[0].Status != string(status) || values[0].EndedAt == nil || values[0].DurationMillis != 2000 || values[0].WorkloadKind != "serverless_agent_bot" {
				t.Fatalf("terminal runs = %#v, %v", values, err)
			}
			if manager.records[record.TaskID].TerminalAt != nil {
				t.Fatal("zero-retention task unexpectedly entered Sandbox retention lifecycle")
			}
		})
	}
}

func TestFinalCreationFailureClosesServerlessObservabilityRun(t *testing.T) {
	now := time.Date(2026, time.August, 27, 10, 0, 0, 0, time.UTC)
	repository := newMemoryRecordRepository()
	record := persistedRecord{
		TaskID: "task-preflight", WorkspaceID: "workspace-a", SandboxID: "sandbox-preflight",
		Request:  CreateRequest{WorkspaceID: "workspace-a", CreatedByUserID: "user-a", Title: "preflight", FlowID: "flow-a", FlowVersion: "1.0.0", RuntimeClass: "serverless", WorkloadID: "bot-a"},
		Creation: CreationState{RunID: "creation-preflight", Status: CreationQueued, Step: CreationAccepted},
	}
	hash, err := creationRequestSHA256(record.Request)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := repository.AcceptCreation(t.Context(), creationAcceptRequest{Record: record, RunID: record.Creation.RunID, IdempotencyKey: "invoke-a", RequestSHA256: hash, InitialStep: string(CreationAccepted)})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.ClaimCreation(t.Context(), creationClaimRequest{WorkerID: "worker-a", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	lease.Job.Attempts = maxCreationAttempts
	runs := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), func() time.Time { return now })
	manager := &Manager{repository: repository, creationRepository: repository, observabilityRuns: runs, now: func() time.Time { return now }, records: map[string]persistedRecord{record.TaskID: accepted.Record}}
	if _, err := manager.ensureObservabilityRun(t.Context(), accepted.Record); err != nil {
		t.Fatal(err)
	}
	now = now.Add(4 * time.Second)
	manager.finishCreationFailure(t.Context(), lease, "preflight_failed", errors.New("published Flow preflight failed"))
	values, err := manager.ListObservabilityRuns(t.Context(), record.WorkspaceID)
	if err != nil || len(values) != 1 || values[0].Status != "failed" || values[0].EndedAt == nil || values[0].DurationMillis != 4000 {
		t.Fatalf("failed creation runs = %#v, %v", values, err)
	}
}

func TestRunIndexFallbackKeepsAllTokenBucketsAndNonOverlappingTotal(t *testing.T) {
	report := reportFromObservabilityRunIndex(observabilityrun.Run{
		TaskID: "task-a", InputTokens: 100, OutputTokens: 40, UnclassifiedTokens: 7,
		ReasoningTokens: 25, CacheReadTokens: 12, CacheWriteTokens: 3,
	})
	if report.Overview.Tokens.Reasoning != 25 || report.Overview.Tokens.CacheRead != 12 || report.Overview.Tokens.CacheWrite != 3 || report.Overview.Tokens.Unclassified != 7 || report.Overview.Tokens.Total() != 162 {
		t.Fatalf("fallback token usage = %#v", report.Overview.Tokens)
	}
}

func TestTaskRecoveryRetriesObservationWithoutResendingExecution(t *testing.T) {
	record := persistedRecord{
		TaskID: "task-existing-run", WorkspaceID: "workspace-a", SandboxID: "sandbox-a",
		Creation: CreationState{Status: CreationSucceeded}, RuntimeGeneration: 1, ActiveExecutionGeneration: 1,
	}
	handle := sandbox.Handle{TaskID: record.SandboxID, Endpoint: "http://runner:8081"}
	runner := &fakeRunner{
		snapshot:    TaskSnapshot{TaskID: record.TaskID, WorkspaceID: record.WorkspaceID, Status: TaskRunning},
		snapshotErr: context.DeadlineExceeded,
	}
	manager := &Manager{
		provider: &fakeProvider{listed: []sandbox.Handle{handle}},
		records:  map[string]persistedRecord{record.TaskID: record}, routes: make(map[string]*route),
		dialRunnerAccess: func(sandbox.RunnerAccess, string) (runnerport.Client, error) { return runner, nil },
		resolveGit: func(context.Context, string, string, *gitconnector.Selection) (gitconnector.ResolvedCredential, error) {
			t.Fatal("route recovery resolved credentials before an authoritative absence")
			return gitconnector.ResolvedCredential{}, nil
		},
	}
	if err := manager.recover(t.Context()); !errors.Is(err, context.DeadlineExceeded) || manager.routes[record.TaskID] != nil {
		t.Fatalf("transient observation failure was not retained for retry: route=%+v err=%v", manager.routes[record.TaskID], err)
	}
	runner.snapshotErr = nil
	if err := manager.recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	value := manager.routes[record.TaskID]
	if value == nil || value.runner != runner || value.lost || len(runner.created.ManifestYAML) != 0 {
		t.Fatalf("existing execution was not restored as a read-only observation: route=%+v", value)
	}
}

func TestObserveTerminalRejectsOldRuntimeGeneration(t *testing.T) {
	record := persistedRecord{
		TaskID: "task-new-generation", WorkspaceID: "workspace-a", SandboxID: "sandbox-new",
		Creation: CreationState{Status: CreationSucceeded}, RuntimeGeneration: 2, ActiveExecutionGeneration: 2,
	}
	repository := newMemoryRecordRepository(record)
	now := time.Now
	runs := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), now)
	manager := &Manager{ctx: t.Context(), now: now, repository: repository, observabilityRuns: runs, records: map[string]persistedRecord{record.TaskID: record}}
	if _, err := manager.ensureObservabilityRun(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	manager.observeTerminal(t.Context(), record.TaskID, sandbox.Handle{TaskID: record.SandboxID}, &fakeRunner{}, TaskSnapshot{
		TaskID: record.TaskID, WorkspaceID: record.WorkspaceID, Status: TaskCompleted, RuntimeGeneration: 1, ExecutionGeneration: 2,
	})
	current, err := repository.Get(t.Context(), record.TaskID)
	if err != nil || current.TerminalAt != nil {
		t.Fatalf("old runtime closed task: record=%+v err=%v", current, err)
	}
	observed, err := runs.GetByTask(t.Context(), record.WorkspaceID, record.TaskID)
	if err != nil || observed.EndedAt != nil {
		t.Fatalf("old runtime closed observability run: run=%+v err=%v", observed, err)
	}
}

type sporadicRunIndexRepository struct {
	observabilityrun.Repository
	unavailable bool
}

func (r *sporadicRunIndexRepository) GetByTask(ctx context.Context, taskID string) (observabilityrun.Run, error) {
	if r.unavailable {
		return observabilityrun.Run{}, errors.New("temporary observability index outage")
	}
	return r.Repository.GetByTask(ctx, taskID)
}

func TestObservabilityRepairConvergesFailedCreationWithoutQuery(t *testing.T) {
	now := time.Now().UTC()
	completedAt := now
	acceptedAt := completedAt.Add(-42 * time.Second)
	record := persistedRecord{
		TaskID: "task-index-outage", WorkspaceID: "workspace-a", SandboxID: "sandbox-a",
		Creation: CreationState{Status: CreationFailed, AcceptedAt: acceptedAt, CompletedAt: &completedAt},
	}
	repository := newMemoryRecordRepository(record)
	index := &sporadicRunIndexRepository{Repository: observabilityruntest.NewMemoryRepository(), unavailable: true}
	clock := func() time.Time { return now }
	runs := observabilityrun.NewService(index, clock)
	manager := &Manager{ctx: t.Context(), now: clock, repository: repository, observabilityRuns: runs, records: map[string]persistedRecord{record.TaskID: record}}
	manager.restoreObservabilityIndex()
	manager.repairObservabilityIndex(t.Context())
	index.unavailable = false
	now = now.Add(time.Minute)
	manager.repairObservabilityIndex(t.Context())
	observed, err := runs.GetByTask(t.Context(), record.WorkspaceID, record.TaskID)
	if err != nil || observed.Status != string(TaskFailed) || observed.EndedAt == nil || !observed.EndedAt.Equal(completedAt) || !observed.StartedAt.Equal(acceptedAt) || observed.DurationMillis != 42_000 {
		t.Fatalf("background repair did not settle accepted Task: run=%+v err=%v", observed, err)
	}
}
