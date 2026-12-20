package remotetask

import (
	"context"
	"errors"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
)

type approvalResultRunner struct {
	*fakeRunner
	result                  runnerport.Execution
	lookup                  runnerport.CommandResult
	applyCalls, lookupCalls int
}

func (r *approvalResultRunner) ApplyCommand(context.Context, runnerport.ApplyCommandRequest) (runnerport.Execution, error) {
	r.applyCalls++
	return r.result, nil
}
func (r *approvalResultRunner) GetCommandResult(context.Context, runnerport.ApplyCommandRequest) (runnerport.CommandResult, error) {
	r.lookupCalls++
	return r.lookup, nil
}

func TestCompletionApprovalUsesActualGenerationAndPreservesTimeout(t *testing.T) {
	for _, test := range []struct {
		name       string
		generation uint64
		decision   runnerport.ApprovalDecision
	}{
		{"request changes", 9, runnerport.ApprovalRequestChanges},
		{"expired request changes", 4, runnerport.ApprovalTimeout},
	} {
		t.Run(test.name, func(t *testing.T) {
			input, manager, runner, _ := approvalResultFixture(t, test.generation, test.decision)
			got, err := manager.DecideCompletionApprovalWithResult(t.Context(), input)
			if err != nil || got.ApprovalJournal[0].Decision != test.decision {
				t.Fatalf("result=%+v err=%v", got, err)
			}
			if manager.records["task"].ActiveExecutionGeneration != int(test.generation) || runner.applyCalls != 1 {
				t.Fatalf("wrong generation or call count: %+v", manager.records["task"])
			}
		})
	}
}

func TestCompletionApprovalRepairsSaveFailureWithoutReplaying(t *testing.T) {
	input, manager, runner, repo := approvalResultFixture(t, 9, runnerport.ApprovalRequestChanges)
	repo.saveErr = errors.New("save unavailable")
	got, err := manager.DecideCompletionApprovalWithResult(t.Context(), input)
	if !errors.Is(err, repo.saveErr) || got.ExecutionGeneration != 9 || manager.records["task"].ActiveExecutionGeneration != 4 {
		t.Fatalf("partial result=%+v err=%v", got, err)
	}
	repo.saveErr = nil
	read, err := manager.GetCompletionApprovalResult(t.Context(), input)
	if err != nil || read.Status != runnerport.CommandResultCompleted || manager.records["task"].ActiveExecutionGeneration != 4 {
		t.Fatalf("query mutated or failed: %+v %v", read, err)
	}
	recovered, err := manager.ReconcileCompletionApproval(t.Context(), input)
	if err != nil || recovered.Status != runnerport.CommandResultCompleted || manager.records["task"].ActiveExecutionGeneration != 9 || runner.applyCalls != 1 {
		t.Fatalf("reconcile=%+v err=%v calls=%d", recovered, err, runner.applyCalls)
	}
	for _, state := range []runnerport.CommandResultStatus{runnerport.CommandResultNotFound, runnerport.CommandResultInProgress, runnerport.CommandResultOutcomeUnknown, runnerport.CommandResultConflict} {
		runner.lookup = runnerport.CommandResult{Status: state}
		result, err := manager.ReconcileCompletionApproval(t.Context(), input)
		if err != nil || result.Status != state || runner.applyCalls != 1 {
			t.Fatalf("unsafe unknown reconciliation: %+v %v", result, err)
		}
	}
}

func approvalResultFixture(t *testing.T, generation uint64, decision runnerport.ApprovalDecision) (taskcontract.CompletionApprovalInput, *Manager, *approvalResultRunner, *memoryRecordRepository) {
	t.Helper()
	input := taskcontract.CompletionApprovalInput{WorkspaceID: "workspace", TaskID: "task", ApprovalID: "approval", RequestedByUserID: "actor", IdempotencyKey: "key", ExpectedExecutionGeneration: 4, Decision: taskcontract.CompletionApprovalRequestChanges, Reason: "fix"}
	record := persistedRecord{TaskID: "task", WorkspaceID: "workspace", ActiveExecutionGeneration: 4}
	repo := newMemoryRecordRepository(record)
	runner := &approvalResultRunner{fakeRunner: &fakeRunner{}, result: runnerport.Execution{TaskID: "task", WorkspaceID: "workspace", ExecutionGeneration: generation, ApprovalJournal: []runnerport.ApprovalRecord{{CommandID: "key", ApprovalID: "approval", Decision: decision}}}}
	runner.lookup = runnerport.CommandResult{Status: runnerport.CommandResultCompleted, Execution: &runner.result}
	manager := &Manager{ctx: t.Context(), repository: repo, records: map[string]persistedRecord{"task": record}, routes: map[string]*route{"task": {workspaceID: "workspace", runner: runner}}}
	return input, manager, runner, repo
}
