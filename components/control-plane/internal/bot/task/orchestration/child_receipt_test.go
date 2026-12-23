package remotetask

import (
	"errors"
	"io"
	"testing"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestPostgresChildTaskReceiptReadsOnlyMatchingCommittedEvidence(t *testing.T) {
	repository, _, workspace := newPostgresCreationFixture(t, "child-receipt")
	manager := &Manager{repository: repository, creationRepository: repository}
	ctx := t.Context()
	request := taskcontract.CreateRequest{
		WorkspaceID: workspace, IdempotencyKey: "managed:parent:child", CreatedByUserID: "owner",
		Title: "child title", Repository: "git.example/repo", BaseBranch: "main", RequirementText: "original requirement",
	}
	intent, err := taskCreationIntent(request, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = normalizeCreationRequest(&intent); err != nil {
		t.Fatal(err)
	}
	digest, err := creationRequestSHA256(intent)
	if err != nil {
		t.Fatal(err)
	}
	record := persistedRecord{TaskID: "child-task", WorkspaceID: workspace, SandboxID: "sandbox-a", Request: intent,
		Creation: CreationState{RunID: "creation-run", IdempotencyKey: intent.IdempotencyKey, RequestSHA256: digest, Status: CreationQueued, Step: CreationAccepted}}
	if _, err = repository.AcceptCreation(ctx, creationAcceptRequest{Record: record, RunID: record.Creation.RunID, IdempotencyKey: intent.IdempotencyKey, RequestSHA256: digest, InitialStep: string(CreationAccepted)}); err != nil {
		t.Fatal(err)
	}
	if id, err := manager.LookupChildTaskAcceptance(ctx, request); err != nil || id != record.TaskID {
		t.Fatalf("acceptance = %q %v", id, err)
	}
	changed := request
	changed.RequirementText = "changed requirement"
	if id, err := manager.LookupChildTaskAcceptance(ctx, changed); id != "" || !errors.Is(err, errCreationIdempotencyConflict) {
		t.Fatalf("mismatched intent returned %q %v", id, err)
	}
	checkReceiptStatus := func(workspaceID, taskID, key string, want TaskStatus) {
		t.Helper()
		status, title, err := manager.LookupChildTaskTerminal(ctx, workspaceID, taskID, key)
		if err != nil || status != want || (want != "" && title != "child title") {
			t.Fatalf("terminal receipt = %q %q %v, want %q", status, title, err, want)
		}
	}
	checkReceiptStatus(workspace, record.TaskID, intent.IdempotencyKey, "")
	lease, err := repository.ClaimCreation(ctx, creationClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	record = lease.Record
	record.Creation.Status = CreationFailed
	if _, err = repository.ApplyCreation(ctx, lease, creationUpdate{
		Disposition: creationFail, Step: "preflight", Record: &record, ExpectedRevision: record.Revision, FailureCode: "invalid",
	}); err != nil {
		t.Fatal(err)
	}
	checkReceiptStatus(workspace, record.TaskID, intent.IdempotencyKey, TaskFailed)
	checkReceiptStatus("other-workspace", record.TaskID, intent.IdempotencyKey, "")
	checkReceiptStatus(workspace, record.TaskID, "other-invocation", "")
	checkReceiptStatus(workspace, "other-task", intent.IdempotencyKey, "")

	if _, err = repository.RetryCreation(ctx, creationRetryRequest{WorkspaceID: workspace, TaskID: record.TaskID}); err != nil {
		t.Fatal(err)
	}
	checkReceiptStatus(workspace, record.TaskID, intent.IdempotencyKey, "")
	lease, err = repository.ClaimCreation(ctx, creationClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	record = lease.Record
	record.Creation.Status = CreationSucceeded
	created, err := repository.ApplyCreation(ctx, lease, creationUpdate{
		Disposition: creationComplete, Step: string(CreationDone), Record: &record, ExpectedRevision: record.Revision,
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	record = created.Record
	record.TerminalAt = &now
	record, err = repository.SaveTerminalWithLearning(ctx, record, record.Revision, TaskSnapshot{
		TaskID: record.TaskID, WorkspaceID: workspace, CreatedByUserID: request.CreatedByUserID, Title: request.Title,
		Status: TaskCompleted, ExecutionGeneration: record.ActiveExecutionGeneration,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	checkReceiptStatus(workspace, record.TaskID, intent.IdempotencyKey, TaskCompleted)
	record.ActiveExecutionGeneration++
	record, err = repository.Save(ctx, record, record.Revision)
	if err != nil {
		t.Fatal(err)
	}
	checkReceiptStatus(workspace, record.TaskID, intent.IdempotencyKey, "")
	record.FinalSnapshot = &TaskSnapshot{
		TaskID: record.TaskID, WorkspaceID: workspace, CreatedByUserID: request.CreatedByUserID, Title: request.Title,
		Status: TaskFailed, ExecutionGeneration: record.ActiveExecutionGeneration,
	}
	if _, err := repository.Save(ctx, record, record.Revision); err != nil {
		t.Fatal(err)
	}
	checkReceiptStatus(workspace, record.TaskID, intent.IdempotencyKey, TaskFailed)
}

func TestChildAcceptanceCommitSeparatesLostReplyFromRollback(t *testing.T) {
	for _, tc := range []struct {
		err     error
		unknown bool
	}{
		{io.ErrUnexpectedEOF, true},
		{pgx.ErrTxCommitRollback, false},
		{&pgconn.PgError{Severity: "ERROR", Code: "23505"}, false},
		{&pgconn.PgError{Severity: "ERROR", Code: "40003"}, true},
		{&pgconn.PgError{Severity: "FATAL", Code: "57P01"}, true},
	} {
		wrapped := checkCreationAcceptance(t.Context(), CreateRequest{}, "id", creationAcceptance{}, creationCommitError(tc.err))
		if !errors.Is(wrapped, tc.err) || errors.Is(wrapped, ErrTaskAcceptanceUnknown) != tc.unknown {
			t.Fatalf("commit classification: %v", wrapped)
		}
	}
}
