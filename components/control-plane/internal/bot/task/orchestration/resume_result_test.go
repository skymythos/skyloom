package remotetask

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
)

// 查询只返回Apply已经留下的原key回执；没有收到命令时明确not_found，不会凭fixture预言成功。
func (r *recoveryRunner) GetCommandResult(_ context.Context, request runnerport.ApplyCommandRequest) (runnerport.CommandResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lookups = append(r.lookups, request)
	if execution, ok := r.receipts[request.IdempotencyKey]; ok {
		for _, received := range r.calls {
			if received.IdempotencyKey == request.IdempotencyKey && !reflect.DeepEqual(normalizeResumeLookup(received), normalizeResumeLookup(request)) {
				return runnerport.CommandResult{Status: runnerport.CommandResultConflict}, nil
			}
		}
		return runnerport.CommandResult{Status: runnerport.CommandResultCompleted, Execution: &execution}, nil
	}
	return runnerport.CommandResult{Status: runnerport.CommandResultNotFound}, nil
}

func TestResumeResultSurvivesLaterGenerationAndCredentialRotation(t *testing.T) {
	m, runner, journal, _, _ := resumeRecoveryFixture(t)
	runner.loseResponse = true
	if err := m.ResumeStage(t.Context(), resumeInput()); err != nil {
		t.Fatal(err)
	}
	record := m.records[resumeInput().TaskID]
	record.ActiveExecutionGeneration = 6
	record.RetentionExecutionGeneration = 6
	record.SnapshotID = "retain-six"
	terminal := time.Now().UTC()
	record.TerminalAt = &terminal
	record.RetainUntil = &terminal
	m.records[record.TaskID] = record
	m.resolveGit = func(context.Context, string, string, *gitconnector.Selection) (gitconnector.ResolvedCredential, error) {
		t.Error("receipt lookup resolved current credentials")
		return gitconnector.ResolvedCredential{}, gitconnector.ErrRevisionConflict
	}
	if err := m.ResumeStage(t.Context(), resumeInput()); err != nil {
		t.Fatal(err)
	}
	stored, err := journal.Get(t.Context(), resumeKey())
	if err != nil || stored.Status != "applied" {
		t.Fatalf("command=%+v err=%v", stored, err)
	}
	var receipt struct {
		Generation uint64 `json:"generation"`
	}
	if err = json.Unmarshal(stored.Receipt, &receipt); err != nil || receipt.Generation != 5 {
		t.Fatalf("receipt=%s err=%v", stored.Receipt, err)
	}
	if !reflect.DeepEqual(m.records[record.TaskID], record) || len(runner.requests()) != 1 {
		t.Fatal("old receipt changed current generation/retention or replayed")
	}
}

func TestResumeResultKeepsEqualGenerationTerminalRetention(t *testing.T) {
	m, runner, _, _, _ := resumeRecoveryFixture(t)
	runner.loseResponse = true
	if err := m.ResumeStage(t.Context(), resumeInput()); err != nil {
		t.Fatal(err)
	}
	record := m.records[resumeInput().TaskID]
	record.ActiveExecutionGeneration = 5
	record.RetentionExecutionGeneration = 5
	record.SnapshotID = "retain-five"
	terminal := time.Now().UTC()
	record.TerminalAt = &terminal
	m.records[record.TaskID] = record
	if err := m.ResumeStage(t.Context(), resumeInput()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(record, m.records[record.TaskID]) {
		t.Fatal("equal-generation receipt cleared terminal retention")
	}
}

type resumeLookupRunner struct {
	*recoveryRunner
	status    runnerport.CommandResultStatus
	lookupErr error
	execution *runnerport.Execution
}

func (r *resumeLookupRunner) GetCommandResult(context.Context, runnerport.ApplyCommandRequest) (runnerport.CommandResult, error) {
	return runnerport.CommandResult{Status: r.status, Execution: r.execution}, r.lookupErr
}

func TestResumeResultPendingEvidenceNeverReplays(t *testing.T) {
	for _, test := range []struct {
		name   string
		status runnerport.CommandResultStatus
		err    error
	}{
		{"running", runnerport.CommandResultInProgress, nil}, {"unknown", runnerport.CommandResultOutcomeUnknown, nil}, {"transport", "", context.DeadlineExceeded},
	} {
		t.Run(test.name, func(t *testing.T) {
			m, runner, journal, _, _ := resumeRecoveryFixture(t)
			m.routes[resumeInput().TaskID].runner = &resumeLookupRunner{recoveryRunner: runner, status: test.status, lookupErr: test.err}
			if err := m.ResumeStage(t.Context(), resumeInput()); err != nil {
				t.Fatal(err)
			}
			stored, err := journal.Get(t.Context(), resumeKey())
			if err != nil || stored.Status != "pending" || len(runner.requests()) != 0 {
				t.Fatalf("pending=%+v calls=%d err=%v", stored, len(runner.requests()), err)
			}
		})
	}
}

func TestResumeResultNotFoundRejectsObsoleteUndispatchedIntent(t *testing.T) {
	for _, generation := range []int{5, 6} {
		t.Run(fmt.Sprint(generation), func(t *testing.T) {
			m, runner, journal, _, _ := resumeRecoveryFixture(t)
			m.routes[resumeInput().TaskID].runner = &resumeLookupRunner{recoveryRunner: runner, status: runnerport.CommandResultInProgress}
			if err := m.ResumeStage(t.Context(), resumeInput()); err != nil {
				t.Fatal(err)
			}
			record := m.records[resumeInput().TaskID]
			record.ActiveExecutionGeneration = generation
			m.records[record.TaskID] = record
			m.routes[record.TaskID].runner = runner
			if err := m.ResumeStage(t.Context(), resumeInput()); !errors.Is(err, ErrStageNotResumable) {
				t.Fatalf("not_found late generation=%v", err)
			}
			stored, err := journal.Get(t.Context(), resumeKey())
			if err != nil || stored.Failure != "generation_conflict" || len(runner.requests()) != 0 {
				t.Fatalf("stored=%+v err=%v", stored, err)
			}
		})
	}
}

func TestResumeResultRevokedActorCannotReadCompletedReceipt(t *testing.T) {
	m, runner, journal, revoked, _ := resumeRecoveryFixture(t)
	runner.loseResponse = true
	if err := m.ResumeStage(t.Context(), resumeInput()); err != nil {
		t.Fatal(err)
	}
	revoked.Store(true)
	if err := m.ResumeStage(t.Context(), resumeInput()); !errors.Is(err, taskpolicy.ErrForbidden) {
		t.Fatal(err)
	}
	stored, err := journal.Get(t.Context(), resumeKey())
	if err != nil || stored.Status != "rejected" {
		t.Fatalf("stored=%+v err=%v", stored, err)
	}
}

func normalizeResumeLookup(request runnerport.ApplyCommandRequest) runnerport.ApplyCommandRequest {
	value := request.Command.(runnerport.ResumeStageCommand)
	value.Git.CredentialRevision = 0
	value.Publish = runnerport.PublishConfig{}
	request.Command = value
	return request
}

type resumeWithoutResultReader struct{ runnerport.Client }

func TestResumeResultMissingReaderKeepsLaterGenerationPending(t *testing.T) {
	for _, generation := range []int{5, 6} {
		t.Run(fmt.Sprint(generation), func(t *testing.T) {
			m, runner, journal, _, _ := resumeRecoveryFixture(t)
			m.routes[resumeInput().TaskID].runner = &resumeLookupRunner{recoveryRunner: runner, status: runnerport.CommandResultInProgress}
			if err := m.ResumeStage(t.Context(), resumeInput()); err != nil {
				t.Fatal(err)
			}
			record := m.records[resumeInput().TaskID]
			record.ActiveExecutionGeneration = generation
			m.records[record.TaskID] = record
			m.routes[record.TaskID].runner = resumeWithoutResultReader{Client: runner}
			if err := m.ResumeStage(t.Context(), resumeInput()); err != nil {
				t.Fatal(err)
			}
			stored, err := journal.Get(t.Context(), resumeKey())
			if err != nil || stored.Status != "pending" || len(runner.requests()) != 0 {
				t.Fatalf("stored=%+v err=%v", stored, err)
			}
		})
	}
}

func TestResumeResultLegacyReaderlessRuntimeDispatchesOnlyUnchangedIntent(t *testing.T) {
	m, runner, journal, _, _ := resumeRecoveryFixture(t)
	m.routes[resumeInput().TaskID].runner = &resumeLookupRunner{recoveryRunner: runner, status: runnerport.CommandResultInProgress}
	if err := m.ResumeStage(t.Context(), resumeInput()); err != nil {
		t.Fatal(err)
	}
	m.routes[resumeInput().TaskID].runner = resumeWithoutResultReader{Client: runner}
	if err := m.ResumeStage(t.Context(), resumeInput()); err != nil {
		t.Fatal(err)
	}
	stored, err := journal.Get(t.Context(), resumeKey())
	if err != nil || stored.Status != "applied" || len(runner.requests()) != 1 {
		t.Fatalf("stored=%+v err=%v", stored, err)
	}
}

func TestResumeResultInvalidCompletedProofStaysPending(t *testing.T) {
	for _, execution := range []*runnerport.Execution{
		nil,
		{TaskID: "wrong-task", WorkspaceID: "w", ExecutionGeneration: 5, RuntimeGeneration: 3, Checkpoint: testResumeCheckpoint()},
		{TaskID: resumeInput().TaskID, WorkspaceID: "other", ExecutionGeneration: 5, RuntimeGeneration: 3, Checkpoint: testResumeCheckpoint()},
		{TaskID: resumeInput().TaskID, WorkspaceID: "w", ExecutionGeneration: 6, RuntimeGeneration: 3, Checkpoint: testResumeCheckpoint()},
		{TaskID: resumeInput().TaskID, WorkspaceID: "w", ExecutionGeneration: 5, RuntimeGeneration: 4, Checkpoint: testResumeCheckpoint()},
		{TaskID: resumeInput().TaskID, WorkspaceID: "w", ExecutionGeneration: 5, RuntimeGeneration: 3},
	} {
		m, runner, journal, _, _ := resumeRecoveryFixture(t)
		m.routes[resumeInput().TaskID].runner = &resumeLookupRunner{recoveryRunner: runner, status: runnerport.CommandResultCompleted, execution: execution}
		if err := m.ResumeStage(t.Context(), resumeInput()); err != nil {
			t.Fatal(err)
		}
		stored, err := journal.Get(t.Context(), resumeKey())
		if err != nil || stored.Status != "pending" || len(runner.requests()) != 0 {
			t.Fatalf("observed=%+v stored=%+v err=%v", execution, stored, err)
		}
	}
}

func TestResumeResultConflictRejectsWithoutDispatch(t *testing.T) {
	m, runner, journal, _, _ := resumeRecoveryFixture(t)
	m.routes[resumeInput().TaskID].runner = &resumeLookupRunner{recoveryRunner: runner, status: runnerport.CommandResultConflict}
	if err := m.ResumeStage(t.Context(), resumeInput()); !errors.Is(err, ErrStageNotResumable) {
		t.Fatal(err)
	}
	stored, err := journal.Get(t.Context(), resumeKey())
	if err != nil || stored.Status != "rejected" || stored.Failure != "recovery_rejected" || len(runner.requests()) != 0 {
		t.Fatalf("stored=%+v err=%v", stored, err)
	}
}

func TestResumeResultPreservesAlreadyObservedRetentionBeforeGenerationCatchup(t *testing.T) {
	m, runner, _, _, _ := resumeRecoveryFixture(t)
	runner.loseResponse = true
	if err := m.ResumeStage(t.Context(), resumeInput()); err != nil {
		t.Fatal(err)
	}
	record := m.records[resumeInput().TaskID]
	record.RetentionExecutionGeneration = 5
	record.SnapshotID = "already-terminal-five"
	terminal := time.Now().UTC()
	record.TerminalAt = &terminal
	m.records[record.TaskID] = record
	if err := m.ResumeStage(t.Context(), resumeInput()); err != nil {
		t.Fatal(err)
	}
	got := m.records[record.TaskID]
	if got.ActiveExecutionGeneration != 5 || got.SnapshotID != record.SnapshotID || got.TerminalAt == nil || got.RetentionExecutionGeneration != 5 {
		t.Fatalf("current=%+v", got)
	}
}
