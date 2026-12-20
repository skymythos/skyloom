package remotetask

import (
	"errors"
	"testing"
	"time"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

func TestNormalizeCreateKnowledgeBaseIDs(t *testing.T) {
	values := normalizeCreateKnowledgeBaseIDs([]string{" kb-b ", "kb-a", "kb-b", ""})
	if len(values) != 2 || values[0] != "kb-a" || values[1] != "kb-b" {
		t.Fatalf("normalized knowledge base ids = %#v", values)
	}
}

func TestCreationRequestSHA256IsStableAndExcludesResolvedFields(t *testing.T) {
	first := CreateRequest{
		WorkspaceID: "workspace-a", ProjectID: "project-a", Title: "ship feature",
		FlowID: "feature-delivery", FlowVersion: "v1", Repository: "https://github.com/example/repo", BaseBranch: "main",
		FlowInputs: map[string]string{"b": "2", "a": "1"}, ModelRef: llmgateway.ModelRef{GatewayID: "gateway-a", Model: "model-a"},
		CreatedByUserID: "user-a",
	}
	second := first
	second.FlowInputs = map[string]string{"a": "1", "b": "2"}
	second.TaskID = "server-generated-task"
	second.FrozenAt = time.Now()
	second.KnowledgeSnapshotID = "server-generated-knowledge"
	second.KnowledgeSnapshotSHA256 = "server-generated-digest"
	second.Git = GitSelection{ConnectorID: "server-generated-connector"}
	second.Runtime = RuntimeSelection{Revision: 99}
	firstHash, err := creationRequestSHA256(first)
	if err != nil {
		t.Fatal(err)
	}
	secondHash, err := creationRequestSHA256(second)
	if err != nil {
		t.Fatal(err)
	}
	if firstHash != secondHash || !validCreationRequestSHA256(firstHash) {
		t.Fatalf("stable intent hash mismatch: first=%q second=%q", firstHash, secondHash)
	}
	second.Title = "different intent"
	differentHash, err := creationRequestSHA256(second)
	if err != nil {
		t.Fatal(err)
	}
	if differentHash == firstHash {
		t.Fatal("different caller intent produced the same hash")
	}
}

func TestValidateCreationUpdateRequiresAggregateCASAndValidDisposition(t *testing.T) {
	record := persistedRecord{Revision: 2, TaskID: "task-a", WorkspaceID: "workspace-a", SandboxID: "sandbox-a"}
	if _, err := validateCreationUpdate(creationUpdate{Disposition: creationComplete, Step: "ready", Record: &record, ExpectedRevision: 1}); err != errRecordConflict {
		t.Fatalf("stale aggregate revision error = %v", err)
	}
	if _, err := validateCreationUpdate(creationUpdate{Disposition: creationRetry, Step: "resolve", Record: &record, ExpectedRevision: 2}); err != errInvalidCreationTransition {
		t.Fatalf("retry without schedule/failure error = %v", err)
	}
	if _, err := validateCreationUpdate(creationUpdate{Disposition: creationCheckpoint, Step: "resolved", Record: &record, ExpectedRevision: 2}); err != nil {
		t.Fatalf("valid checkpoint rejected: %v", err)
	}
}

func TestMemoryCreationRepositoryMatchesIdempotencyAndFencingContract(t *testing.T) {
	repository := newMemoryRecordRepository()
	record := persistedRecord{
		TaskID: "task-memory", WorkspaceID: "workspace-memory", SandboxID: "sandbox-memory",
		Request: CreateRequest{WorkspaceID: "workspace-memory", CreatedByUserID: "user-memory", Title: "memory contract"},
	}
	hash, err := creationRequestSHA256(record.Request)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := repository.AcceptCreation(t.Context(), creationAcceptRequest{
		Record: record, RunID: "run-memory", IdempotencyKey: "idem-memory", RequestSHA256: hash, InitialStep: "accepted",
	})
	if err != nil || accepted.Record.Revision != 1 {
		t.Fatalf("AcceptCreation() = %#v, %v", accepted, err)
	}
	retryRecord := record
	retryRecord.TaskID, retryRecord.SandboxID = "ignored-task", "ignored-sandbox"
	retried, err := repository.AcceptCreation(t.Context(), creationAcceptRequest{
		Record: retryRecord, RunID: "ignored-run", IdempotencyKey: "idem-memory", RequestSHA256: hash, InitialStep: "accepted",
	})
	if err != nil || retried.Record.TaskID != record.TaskID || retried.Job.RunID != "run-memory" {
		t.Fatalf("idempotent AcceptCreation() = %#v, %v", retried, err)
	}
	lease, err := repository.ClaimCreation(t.Context(), creationClaimRequest{WorkerID: "worker-memory", LeaseTTL: time.Minute})
	if err != nil || lease.Record.TaskID != record.TaskID {
		t.Fatalf("ClaimCreation() = %#v, %v", lease, err)
	}
	stale := lease
	stale.Job.LeaseToken = "stale"
	updated := lease.Record
	updated.Request.Title = "updated"
	if _, err = repository.ApplyCreation(t.Context(), stale, creationUpdate{
		Disposition: creationComplete, Step: "done", Record: &updated, ExpectedRevision: updated.Revision,
	}); !errors.Is(err, errCreationLeaseLost) {
		t.Fatalf("stale memory lease error = %v", err)
	}
	result, err := repository.ApplyCreation(t.Context(), lease, creationUpdate{
		Disposition: creationComplete, Step: "done", Record: &updated, ExpectedRevision: updated.Revision,
	})
	if err != nil || result.Record.Revision != 2 || result.Record.Request.Title != "updated" || result.Job.State != creationJobSucceeded {
		t.Fatalf("ApplyCreation() = %#v, %v", result, err)
	}
}

func TestRetryCreationRequeuesSameFailedRunAndSandbox(t *testing.T) {
	repository := newMemoryRecordRepository()
	record := persistedRecord{
		TaskID: "task-retry", WorkspaceID: "workspace-retry", SandboxID: "sandbox-stable",
		Request:  CreateRequest{WorkspaceID: "workspace-retry", CreatedByUserID: "user-a", Title: "retry"},
		Creation: CreationState{RunID: "run-stable", Status: CreationQueued, Step: CreationAccepted},
	}
	hash, err := creationRequestSHA256(record.Request)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := repository.AcceptCreation(t.Context(), creationAcceptRequest{Record: record, RunID: "run-stable", IdempotencyKey: "idem-stable", RequestSHA256: hash, InitialStep: string(CreationAccepted)})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.ClaimCreation(t.Context(), creationClaimRequest{WorkerID: "worker-a", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	failedRecord := lease.Record
	failedRecord.Creation.Status = CreationFailed
	failedRecord.Creation.Failure = &persistedCreationFailure{Code: "runner_timeout", Message: "timeout"}
	failed, err := repository.ApplyCreation(t.Context(), lease, creationUpdate{Disposition: creationFail, Step: string(CreationWaitingRunner), Record: &failedRecord, ExpectedRevision: failedRecord.Revision, FailureCode: "runner_timeout", FailureMessage: "timeout"})
	if err != nil {
		t.Fatal(err)
	}
	retried, err := repository.RetryCreation(t.Context(), creationRetryRequest{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID})
	if err != nil {
		t.Fatal(err)
	}
	if retried.Record.TaskID != accepted.Record.TaskID || retried.Record.SandboxID != accepted.Record.SandboxID || retried.Job.RunID != accepted.Job.RunID || retried.Job.State != creationJobQueued || retried.Record.Creation.Status != CreationQueued || retried.Record.Creation.Failure != nil {
		t.Fatalf("RetryCreation() = %#v after %#v", retried, failed)
	}
	if _, err = repository.RetryCreation(t.Context(), creationRetryRequest{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID}); !errors.Is(err, errCreationNotRetryable) {
		t.Fatalf("second RetryCreation() error = %v", err)
	}
}

func TestCancelCreationFencesQueuedJobBeforeClaim(t *testing.T) {
	repository := newMemoryRecordRepository()
	record := persistedRecord{
		TaskID: "task-cancel", WorkspaceID: "workspace-cancel", SandboxID: "sandbox-cancel",
		Request:  CreateRequest{WorkspaceID: "workspace-cancel", CreatedByUserID: "user-a", Title: "cancel"},
		Creation: CreationState{RunID: "run-cancel", Status: CreationQueued, Step: CreationAccepted},
	}
	hash, err := creationRequestSHA256(record.Request)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repository.AcceptCreation(t.Context(), creationAcceptRequest{Record: record, RunID: "run-cancel", IdempotencyKey: "idem-cancel", RequestSHA256: hash, InitialStep: string(CreationAccepted)}); err != nil {
		t.Fatal(err)
	}
	canceled, err := repository.CancelCreation(t.Context(), creationCancelRequest{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID})
	if err != nil || canceled.Job.State != creationJobCanceled || canceled.Job.CompletedAt == nil {
		t.Fatalf("CancelCreation() = %#v, %v", canceled, err)
	}
	replayed, err := repository.CancelCreation(t.Context(), creationCancelRequest{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID})
	if err != nil || replayed.Job.State != creationJobCanceled {
		t.Fatalf("idempotent CancelCreation() = %#v, %v", replayed, err)
	}
	if _, err = repository.ClaimCreation(t.Context(), creationClaimRequest{WorkerID: "worker-a", LeaseTTL: time.Minute}); !errors.Is(err, errCreationJobUnavailable) {
		t.Fatalf("canceled creation was claimable: %v", err)
	}
	if _, err = repository.RetryCreation(t.Context(), creationRetryRequest{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID}); !errors.Is(err, errCreationNotRetryable) {
		t.Fatalf("canceled creation was retryable: %v", err)
	}
}

func TestCancelCreationRejectsLeasedJob(t *testing.T) {
	repository := newMemoryRecordRepository()
	record := persistedRecord{
		TaskID: "task-running", WorkspaceID: "workspace-running", SandboxID: "sandbox-running",
		Request:  CreateRequest{WorkspaceID: "workspace-running", CreatedByUserID: "user-a", Title: "running"},
		Creation: CreationState{RunID: "run-running", Status: CreationQueued, Step: CreationAccepted},
	}
	hash, err := creationRequestSHA256(record.Request)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repository.AcceptCreation(t.Context(), creationAcceptRequest{Record: record, RunID: "run-running", IdempotencyKey: "idem-running", RequestSHA256: hash, InitialStep: string(CreationAccepted)}); err != nil {
		t.Fatal(err)
	}
	if _, err = repository.ClaimCreation(t.Context(), creationClaimRequest{WorkerID: "worker-a", LeaseTTL: time.Minute}); err != nil {
		t.Fatal(err)
	}
	if _, err = repository.CancelCreation(t.Context(), creationCancelRequest{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID}); !errors.Is(err, errCreationRunning) {
		t.Fatalf("CancelCreation() error = %v, want %v", err, errCreationRunning)
	}
}
