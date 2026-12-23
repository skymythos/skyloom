package remotetask

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	workspacecheckpoint "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/checkpoint/v1"
	taskworkspace "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/task/v1"
)

func testResumeCheckpoint() *workspacecheckpoint.Ref {
	return &workspacecheckpoint.Ref{ID: "checkpoint-accepted", SHA256: strings.Repeat("a", 64)}
}

func (runner *fakeRunner) TaskWorkspace(_ context.Context, request taskworkspace.Request, _ string) (taskworkspace.Response, error) {
	scope := request.Target
	scope.ExecutionGeneration = max(runner.snapshot.ExecutionGeneration, 1)
	scope.RuntimeGeneration = max(runner.snapshot.RuntimeGeneration, 1)
	scope.Attempt = 1
	for _, node := range runner.snapshot.WorkNodes {
		if node.ID == scope.WorkNodeID {
			scope.Attempt = max(node.Attempt, 1)
		}
	}
	scope.SessionID = "native-session-current"
	return taskworkspace.Response{Target: scope, Area: request.Area, Payload: json.RawMessage(`{}`)}, runner.snapshotErr
}

func TestResumeFreezesAuthoritativeScopeAndReusesAfterResponseLoss(t *testing.T) {
	manager, runner, journal, _, _ := resumeRecoveryFixture(t)
	runner.snapshot.ExecutionGeneration = 9
	runner.snapshot.WorkNodes = []StageSnapshot{{ID: "code", Attempt: 3}}
	runner.loseResponse = true
	if err := manager.ResumeStage(t.Context(), resumeInput()); err != nil {
		t.Fatal(err)
	}
	accepted, err := journal.Get(t.Context(), resumeKey())
	if err != nil || accepted.ExpectedGeneration != 9 {
		t.Fatalf("intent=%+v err=%v", accepted, err)
	}
	var payload resumePayload
	if err := json.Unmarshal(accepted.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Scope == nil || payload.Scope.Attempt != 3 || payload.Scope.SessionID != "native-session-current" || payload.Input.ExpectedAttempt != 0 {
		t.Fatalf("payload=%+v", payload)
	}
	runner.snapshot.ExecutionGeneration = 10
	runner.snapshot.WorkNodes[0].Attempt = 4
	if err := manager.ResumeStage(t.Context(), resumeInput()); err != nil {
		t.Fatal(err)
	}
	calls := runner.requests()
	first := calls[0].Command.(runnerport.ResumeStageCommand)
	runner.mu.Lock()
	second := runner.lookups[len(runner.lookups)-1].Command.(runnerport.ResumeStageCommand)
	runner.mu.Unlock()
	first.Git.CredentialRevision = 0
	first.Publish = runnerport.PublishConfig{}
	if len(calls) != 1 || !reflect.DeepEqual(first, second) || first.ExpectedAttempt != 3 || first.ExpectedRuntimeGeneration != 3 || first.ExpectedSessionID != "native-session-current" {
		t.Fatalf("fences=%+v %+v", first, second)
	}
	status, err := manager.RecoveryStatus(t.Context(), "w", resumeInput().TaskID, "resume-fixed")
	if err != nil || status.Status != "applied" || !strings.Contains(string(status.Receipt), "checkpoint-accepted") {
		t.Fatalf("receipt=%+v err=%v", status, err)
	}
}

func TestResumeScopeRejectsStalePartialAndWrongRuntimeBeforeAccept(t *testing.T) {
	for _, mutate := range []func(*ResumeStageInput, *recoveryRunner){
		func(in *ResumeStageInput, _ *recoveryRunner) { in.ExpectedAttempt = 1 },
		func(in *ResumeStageInput, _ *recoveryRunner) {
			in.ExpectedExecutionGeneration = 4
			in.ExpectedAttempt = 1
			in.ExpectedRuntimeGeneration = 3
			in.ExpectedSessionID = "old-session"
		},
		func(_ *ResumeStageInput, r *recoveryRunner) { r.snapshot.RuntimeGeneration = 4 },
	} {
		manager, runner, journal, _, _ := resumeRecoveryFixture(t)
		input := resumeInput()
		mutate(&input, runner)
		if err := manager.ResumeStage(t.Context(), input); !errors.Is(err, ErrStageNotResumable) {
			t.Fatalf("err=%v", err)
		}
		if _, err := journal.Get(t.Context(), resumeKey()); !errors.Is(err, recovery.ErrNotFound) {
			t.Fatalf("unbound intent persisted: %v", err)
		}
		if len(runner.requests()) != 0 {
			t.Fatal("stale scope dispatched")
		}
	}
}

func TestResumeUnavailableScopeIsNotAccepted(t *testing.T) {
	manager, _, journal, _, _ := resumeRecoveryFixture(t)
	manager.routes[resumeInput().TaskID].runner = nil
	if err := manager.ResumeStage(t.Context(), resumeInput()); !errors.Is(err, taskpolicy.ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := journal.Get(t.Context(), resumeKey()); !errors.Is(err, recovery.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestResumeRejectionPreservesRetention(t *testing.T) {
	manager, runner, _, _, _ := resumeRecoveryFixture(t)
	record := manager.records[resumeInput().TaskID]
	deadline := time.Now().Add(time.Hour)
	record.TerminalAt = &deadline
	record.RetainUntil = &deadline
	record.SnapshotID = "retained"
	record.SnapshotStatus = "ready"
	record.FinalSnapshot = &TaskSnapshot{TaskID: record.TaskID, Status: TaskCompleted}
	record.RetentionExecutionGeneration = 4
	manager.records[record.TaskID] = record
	runner.commandError = runnerport.ErrResumeBlocked
	if err := manager.ResumeStage(t.Context(), resumeInput()); !errors.Is(err, ErrResumeBlocked) {
		t.Fatal(err)
	}
	if got := manager.records[record.TaskID]; !reflect.DeepEqual(got, record) {
		t.Fatalf("retention changed before acceptance: %+v", got)
	}
}

func TestResumeLegacyPendingCannotRebind(t *testing.T) {
	manager, runner, journal, _, _ := resumeRecoveryFixture(t)
	payload, _ := json.Marshal(resumePayload{Input: resumeInput()})
	if _, err := journal.Accept(t.Context(), recovery.Command{Key: resumeKey(), ActorID: "operator", ExpectedGeneration: 4, Payload: payload}); err != nil {
		t.Fatal(err)
	}
	if err := manager.ResumeStage(t.Context(), resumeInput()); !errors.Is(err, ErrStageNotResumable) {
		t.Fatal(err)
	}
	status, err := journal.Get(t.Context(), resumeKey())
	if err != nil || status.Failure != "resume_scope_missing_or_invalid" || len(runner.requests()) != 0 {
		t.Fatalf("status=%+v err=%v", status, err)
	}
}

func TestResumeCheckpointReceiptRequiresCompleteProof(t *testing.T) {
	scope := taskworkspace.Scope{RuntimeGeneration: 3}
	for _, observed := range []runnerport.Execution{
		{RuntimeGeneration: 3},
		{RuntimeGeneration: 3, Checkpoint: &workspacecheckpoint.Ref{ID: "x", SHA256: "short"}},
		{RuntimeGeneration: 3, Checkpoint: &workspacecheckpoint.Ref{ID: "x", SHA256: strings.Repeat("g", 64)}},
		{RuntimeGeneration: 4, Checkpoint: testResumeCheckpoint()},
	} {
		if _, err := resumeCheckpointReceipt(observed, scope); err == nil {
			t.Fatalf("accepted invalid proof %+v", observed)
		}
	}
}

func TestResumeMissingCheckpointStaysPendingAndRetainsContent(t *testing.T) {
	manager, runner, journal, _, _ := resumeRecoveryFixture(t)
	record := manager.records[resumeInput().TaskID]
	deadline := time.Now().Add(time.Hour)
	record.TerminalAt = &deadline
	record.RetainUntil = &deadline
	record.SnapshotID = "keep"
	manager.records[record.TaskID] = record
	runner.receipts[resumeInput().CommandID] = runnerport.Execution{TaskID: record.TaskID, WorkspaceID: record.WorkspaceID, ExecutionGeneration: 5, RuntimeGeneration: 3}
	if err := manager.ResumeStage(t.Context(), resumeInput()); err != nil {
		t.Fatal(err)
	}
	command, err := journal.Get(t.Context(), resumeKey())
	if err != nil || command.Status != "pending" || len(command.Receipt) != 0 {
		t.Fatalf("command=%+v err=%v", command, err)
	}
	if got := manager.records[record.TaskID]; !reflect.DeepEqual(got, record) {
		t.Fatal("missing proof cleared retention")
	}
}

func TestResumeExplicitCurrentScopeIsAccepted(t *testing.T) {
	manager, _, journal, _, _ := resumeRecoveryFixture(t)
	input := resumeInput()
	input.ExpectedExecutionGeneration = 4
	input.ExpectedAttempt = 1
	input.ExpectedRuntimeGeneration = 3
	input.ExpectedSessionID = "native-session-current"
	if err := manager.ResumeStage(t.Context(), input); err != nil {
		t.Fatal(err)
	}
	command, err := journal.Get(t.Context(), resumeKey())
	if err != nil || command.Status != "applied" {
		t.Fatalf("command=%+v err=%v", command, err)
	}
}

func TestResumeScopeReadErrorDoesNotAccept(t *testing.T) {
	manager, runner, journal, _, _ := resumeRecoveryFixture(t)
	runner.snapshotErr = context.DeadlineExceeded
	if err := manager.ResumeStage(t.Context(), resumeInput()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if _, err := journal.Get(t.Context(), resumeKey()); !errors.Is(err, recovery.ErrNotFound) {
		t.Fatal(err)
	}
}
