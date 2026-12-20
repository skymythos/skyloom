package remotetask

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	workflowmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/workflow"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestPostgresTaskOrchestrationMigrationRoundTripAndCAS(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	repository, err := NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatalf("migration is not idempotent: %v", err)
	}

	suffix := fmt.Sprintf("%x", time.Now().UnixNano())
	workspaceID, taskID, sandboxID := "ws-"+suffix, "task-"+suffix, "sandbox-"+suffix
	if _, err = pool.Exec(t.Context(), "INSERT INTO workspaces(id,name,is_public,created_at,updated_at,organization_id) VALUES($1,$2,false,now(),now(),'00000000-0000-4000-8000-000000000001')", workspaceID, workspaceID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM task_orchestration_records WHERE task_id=$1", taskID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM workspaces WHERE id=$1", workspaceID)
	})

	record, err := repository.Create(t.Context(), persistedRecord{TaskID: taskID, WorkspaceID: workspaceID, SandboxID: sandboxID})
	if err != nil || record.Revision != 1 || record.RuntimeGeneration != 1 || record.ActiveExecutionGeneration != 1 {
		t.Fatalf("Create() = %#v, %v", record, err)
	}
	if _, err = repository.Create(t.Context(), record); !errors.Is(err, errRecordConflict) {
		t.Fatalf("duplicate Create() error = %v", err)
	}

	record.Lost = true
	saved, err := repository.Save(t.Context(), record, record.Revision)
	if err != nil || saved.Revision != 2 || !saved.Lost {
		t.Fatalf("Save() = %#v, %v", saved, err)
	}
	if _, err = repository.Save(t.Context(), record, record.Revision); !errors.Is(err, errRecordConflict) {
		t.Fatalf("stale Save() error = %v", err)
	}
	records, err := repository.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, candidate := range records {
		if candidate.TaskID == taskID {
			found = candidate.Revision == 2 && candidate.Lost && candidate.SandboxID == sandboxID
		}
	}
	if !found {
		t.Fatalf("List() omitted saved record: %#v", records)
	}
	if err = repository.Delete(t.Context(), taskID, 1); !errors.Is(err, errRecordConflict) {
		t.Fatalf("stale Delete() error = %v", err)
	}
	if err = repository.Delete(t.Context(), taskID, saved.Revision); err != nil {
		t.Fatal(err)
	}
}

func TestPostgresTerminalTaskAndMemoryContributionOutboxAreAtomicAndAuditable(t *testing.T) {
	repository, pool, workspaceID := newPostgresCreationFixture(t, "memory-contribution")
	taskID := "task-" + workspaceID
	userID := "00000000-0000-4000-8000-000000000002"
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM task_memory_contribution_outbox WHERE task_id=$1", taskID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM task_orchestration_records WHERE task_id=$1", taskID)
	})
	record, err := repository.Create(t.Context(), persistedRecord{TaskID: taskID, WorkspaceID: workspaceID, SandboxID: "sandbox-" + workspaceID, ActiveExecutionGeneration: 1, Request: CreateRequest{CreatedByUserID: userID, FlowID: "feature-delivery"}})
	if err != nil {
		t.Fatal(err)
	}
	delivery := TaskMemoryContributionDelivery{ID: "task-memory-" + taskID + "-1", TaskID: taskID, WorkspaceID: workspaceID, UserID: userID, FlowID: "feature-delivery", ExecutionGeneration: 1, Artifacts: []TaskMemoryContributionArtifact{{WorkNodeID: "deliver", Attempt: 1, SHA256: "sha256:memory", Content: []byte(`{"apiVersion":"fusion.io/v1alpha1","kind":"MemoryContribution","summary":"verified"}`)}}}
	if _, err = repository.SaveTerminalWithMemoryContribution(t.Context(), record, record.Revision, delivery); err != nil {
		t.Fatal(err)
	}
	status, err := repository.GetTaskMemoryContributionStatus(t.Context(), taskID, 1)
	if err != nil || status == nil || status.Status != "pending" || status.Attempts != 0 {
		t.Fatalf("pending status = %#v, error = %v", status, err)
	}
	claimed, err := repository.ClaimTaskMemoryContributions(t.Context(), "relay-a", 1, time.Minute, time.Now().UTC().Add(time.Second))
	if err != nil || len(claimed) != 1 || claimed[0].ID != delivery.ID {
		t.Fatalf("claimed = %#v, error = %v", claimed, err)
	}
	receipt := workflowmemory.CaptureReceipt{IdempotencyKey: "stable-key", Results: []workflowmemory.ContributionResult{{ID: "memory-real", Title: "真实经验", Revision: 2, State: "confirmed", Scope: "personal"}}}
	if err = repository.RetryTaskMemoryContributionWithReceipt(t.Context(), delivery.ID, "relay-a", "temporary failure", time.Now().UTC(), true, receipt); err != nil {
		t.Fatal(err)
	}
	status, err = repository.GetTaskMemoryContributionStatus(t.Context(), taskID, 1)
	if err != nil || status == nil || status.Status != "failed" || len(status.Results) != 1 || status.Results[0].ID != "memory-real" {
		t.Fatalf("failed result status = %#v, error = %v", status, err)
	}
	if err = repository.RetryFailedTaskMemoryContribution(t.Context(), taskID, 1, "retry-a", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err = repository.RetryFailedTaskMemoryContribution(t.Context(), taskID, 1, "retry-a", time.Now().UTC()); err != nil {
		t.Fatalf("same retry key must be idempotent: %v", err)
	}
	claimed, err = repository.ClaimTaskMemoryContributions(t.Context(), "relay-b", 1, time.Minute, time.Now().UTC().Add(time.Second))
	if err != nil || len(claimed) != 1 || claimed[0].Receipt.Results[0].ID != "memory-real" {
		t.Fatalf("reclaimed receipt = %#v, error = %v", claimed, err)
	}
	if err = repository.CompleteTaskMemoryContributionWithReceipt(t.Context(), delivery.ID, "relay-b", time.Now().UTC(), claimed[0].Receipt); err != nil {
		t.Fatal(err)
	}
	status, err = repository.GetTaskMemoryContributionStatus(t.Context(), taskID, 1)
	if err != nil || status == nil || status.Status != "captured" || len(status.Results) != 1 || status.Results[0].Revision != 2 {
		t.Fatalf("captured status = %#v, error = %v", status, err)
	}
	current, err := repository.Get(t.Context(), taskID)
	if err != nil {
		t.Fatal(err)
	}
	current.ActiveExecutionGeneration = 2
	if _, err = repository.Save(t.Context(), current, current.Revision); err != nil {
		t.Fatal(err)
	}
	if err = repository.RetryFailedTaskMemoryContribution(t.Context(), taskID, 1, "retry-a", time.Now().UTC()); !errors.Is(err, errRecordConflict) {
		t.Fatalf("old generation retry with same key = %v, want conflict", err)
	}
}

func TestPostgresTaskOrchestrationLegacyImportIsIdempotentAndFailsOnConflict(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	repository, err := NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	suffix := fmt.Sprintf("%x", time.Now().UnixNano())
	workspaceID, taskID, sandboxID := "ws-import-"+suffix, "task-import-"+suffix, "sandbox-import-"+suffix
	if _, err = pool.Exec(t.Context(), "INSERT INTO workspaces(id,name,is_public,created_at,updated_at,organization_id) VALUES($1,$2,false,now(),now(),'00000000-0000-4000-8000-000000000001')", workspaceID, workspaceID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM task_orchestration_records WHERE task_id=$1", taskID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM workspaces WHERE id=$1", workspaceID)
	})

	path := filepath.Join(t.TempDir(), "legacy.json")
	writeState := func(record persistedRecord) {
		t.Helper()
		content, marshalErr := json.Marshal(legacyPersistedState{Version: 3, Records: []persistedRecord{record}})
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		if writeErr := os.WriteFile(path, content, 0o600); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	record := persistedRecord{TaskID: taskID, WorkspaceID: workspaceID, SandboxID: sandboxID}
	writeState(record)
	if imported, importErr := repository.ImportLegacyFile(t.Context(), path); importErr != nil || imported != 1 {
		t.Fatalf("first import = %d, %v", imported, importErr)
	}
	if imported, importErr := repository.ImportLegacyFile(t.Context(), path); importErr != nil || imported != 0 {
		t.Fatalf("idempotent import = %d, %v", imported, importErr)
	}
	record.Lost = true
	writeState(record)
	if _, importErr := repository.ImportLegacyFile(t.Context(), path); importErr == nil {
		t.Fatal("conflicting legacy record was accepted")
	}
}

func TestPostgresTaskCreationAcceptIsAtomicAndIdempotent(t *testing.T) {
	repository, pool, workspaceID := newPostgresCreationFixture(t, "accept")
	userID := "user-accept"
	record := persistedRecord{
		TaskID:      "task-accept-" + workspaceID,
		WorkspaceID: workspaceID,
		SandboxID:   "sandbox-accept-" + workspaceID,
		Request: CreateRequest{
			WorkspaceID: workspaceID, CreatedByUserID: userID, Title: "same intent",
			FlowID: "feature-delivery", FlowVersion: "v1", Repository: "https://github.com/example/repo", BaseBranch: "main",
			FlowInputs: map[string]string{"b": "2", "a": "1"},
		},
	}
	hash, err := creationRequestSHA256(record.Request)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := repository.AcceptCreation(t.Context(), creationAcceptRequest{
		Record: record, RunID: "run-accept-" + workspaceID, IdempotencyKey: "idem-accept", RequestSHA256: hash, InitialStep: "accepted",
	})
	if err != nil {
		t.Fatal(err)
	}
	if accepted.Record.Revision != 1 || accepted.Job.State != creationJobQueued || accepted.Job.TaskID != record.TaskID || accepted.Job.RequestSHA256 != hash {
		t.Fatalf("unexpected acceptance: %#v", accepted)
	}

	retryRecord := record
	retryRecord.TaskID = "task-ignored-" + workspaceID
	retryRecord.SandboxID = "sandbox-ignored-" + workspaceID
	retried, err := repository.AcceptCreation(t.Context(), creationAcceptRequest{
		Record: retryRecord, RunID: "run-ignored-" + workspaceID, IdempotencyKey: "idem-accept", RequestSHA256: hash, InitialStep: "accepted",
	})
	if err != nil {
		t.Fatal(err)
	}
	if retried.Record.TaskID != record.TaskID || retried.Job.RunID != accepted.Job.RunID {
		t.Fatalf("idempotent retry created another identity: %#v", retried)
	}
	var ignoredRecords int
	if err = pool.QueryRow(t.Context(), "SELECT count(*) FROM task_orchestration_records WHERE task_id=$1", retryRecord.TaskID).Scan(&ignoredRecords); err != nil || ignoredRecords != 0 {
		t.Fatalf("idempotent retry left a second Task record: count=%d err=%v", ignoredRecords, err)
	}

	different := record.Request
	different.Title = "different intent"
	differentHash, err := creationRequestSHA256(different)
	if err != nil {
		t.Fatal(err)
	}
	differentRecord := retryRecord
	differentRecord.Request = different
	if _, err = repository.AcceptCreation(t.Context(), creationAcceptRequest{
		Record: differentRecord, RunID: "run-conflict-" + workspaceID, IdempotencyKey: "idem-accept", RequestSHA256: differentHash, InitialStep: "accepted",
	}); !errors.Is(err, errCreationIdempotencyConflict) {
		t.Fatalf("different request reused idempotency key: %v", err)
	}

	baseline, err := repository.Create(t.Context(), persistedRecord{
		TaskID: "task-baseline-" + workspaceID, WorkspaceID: workspaceID, SandboxID: "sandbox-conflict-" + workspaceID,
	})
	if err != nil {
		t.Fatal(err)
	}
	conflictingRecord := record
	conflictingRecord.TaskID = "task-rollback-" + workspaceID
	conflictingRecord.SandboxID = baseline.SandboxID
	if _, err = repository.AcceptCreation(t.Context(), creationAcceptRequest{
		Record: conflictingRecord, RunID: "run-rollback-" + workspaceID, IdempotencyKey: "idem-rollback", RequestSHA256: hash, InitialStep: "accepted",
	}); !errors.Is(err, errRecordConflict) {
		t.Fatalf("duplicate Sandbox identity error = %v", err)
	}
	var rolledBackRecords, rolledBackJobs int
	if err = pool.QueryRow(t.Context(), "SELECT count(*) FROM task_orchestration_records WHERE task_id=$1", conflictingRecord.TaskID).Scan(&rolledBackRecords); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(t.Context(), "SELECT count(*) FROM task_creation_jobs WHERE run_id=$1", "run-rollback-"+workspaceID).Scan(&rolledBackJobs); err != nil {
		t.Fatal(err)
	}
	if rolledBackRecords != 0 || rolledBackJobs != 0 {
		t.Fatalf("failed Accept was not atomic: records=%d jobs=%d", rolledBackRecords, rolledBackJobs)
	}
}

func TestPostgresTaskCreationConcurrentAcceptReturnsOneTask(t *testing.T) {
	repository, pool, workspaceID := newPostgresCreationFixture(t, "concurrent")
	request := CreateRequest{WorkspaceID: workspaceID, CreatedByUserID: "user-concurrent", Title: "one intent"}
	hash, err := creationRequestSHA256(request)
	if err != nil {
		t.Fatal(err)
	}
	const callers = 8
	results := make(chan creationAcceptance, callers)
	errorsSeen := make(chan error, callers)
	var group sync.WaitGroup
	for index := 0; index < callers; index++ {
		group.Add(1)
		go func(index int) {
			defer group.Done()
			accepted, acceptErr := repository.AcceptCreation(t.Context(), creationAcceptRequest{
				Record: persistedRecord{
					TaskID: fmt.Sprintf("task-concurrent-%d-%s", index, workspaceID), WorkspaceID: workspaceID,
					SandboxID: fmt.Sprintf("sandbox-concurrent-%d-%s", index, workspaceID), Request: request,
				},
				RunID: fmt.Sprintf("run-concurrent-%d-%s", index, workspaceID), IdempotencyKey: "idem-concurrent",
				RequestSHA256: hash, InitialStep: "accepted",
			})
			if acceptErr != nil {
				errorsSeen <- acceptErr
				return
			}
			results <- accepted
		}(index)
	}
	group.Wait()
	close(results)
	close(errorsSeen)
	for acceptErr := range errorsSeen {
		t.Fatalf("concurrent Accept failed: %v", acceptErr)
	}
	var taskID, runID string
	count := 0
	for accepted := range results {
		count++
		if taskID == "" {
			taskID, runID = accepted.Record.TaskID, accepted.Job.RunID
		}
		if accepted.Record.TaskID != taskID || accepted.Job.RunID != runID {
			t.Fatalf("concurrent Accept returned multiple identities: first=%s/%s got=%s/%s", taskID, runID, accepted.Record.TaskID, accepted.Job.RunID)
		}
	}
	if count != callers {
		t.Fatalf("concurrent Accept results=%d want=%d", count, callers)
	}
	var recordCount, jobCount int
	if err = pool.QueryRow(t.Context(), "SELECT count(*) FROM task_orchestration_records WHERE workspace_id=$1", workspaceID).Scan(&recordCount); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(t.Context(), "SELECT count(*) FROM task_creation_jobs WHERE workspace_id=$1", workspaceID).Scan(&jobCount); err != nil {
		t.Fatal(err)
	}
	if recordCount != 1 || jobCount != 1 {
		t.Fatalf("concurrent Accept persisted records=%d jobs=%d", recordCount, jobCount)
	}
}

func TestPostgresTaskCreationClaimRenewAndFencedApply(t *testing.T) {
	repository, pool, workspaceID := newPostgresCreationFixture(t, "lease")
	record := persistedRecord{
		TaskID: "task-lease-" + workspaceID, WorkspaceID: workspaceID, SandboxID: "sandbox-lease-" + workspaceID,
		Request: CreateRequest{WorkspaceID: workspaceID, CreatedByUserID: "user-lease", Title: "lease test"},
	}
	hash, err := creationRequestSHA256(record.Request)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repository.AcceptCreation(t.Context(), creationAcceptRequest{
		Record: record, RunID: "run-lease-" + workspaceID, IdempotencyKey: "idem-lease", RequestSHA256: hash, InitialStep: "accepted",
	}); err != nil {
		t.Fatal(err)
	}
	lease, err := repository.ClaimCreation(t.Context(), creationClaimRequest{WorkerID: "worker-a", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if lease.Record.TaskID != record.TaskID || lease.Job.Attempts != 1 || lease.Job.LeaseToken == "" || lease.Job.State != creationJobLeased {
		t.Fatalf("unexpected claim: %#v", lease)
	}
	if _, err = repository.ClaimCreation(t.Context(), creationClaimRequest{WorkerID: "worker-b", LeaseTTL: time.Minute}); !errors.Is(err, errCreationJobUnavailable) {
		t.Fatalf("leased job was claimed twice: %v", err)
	}
	renewed, err := repository.RenewCreation(t.Context(), lease, time.Minute)
	if err != nil || renewed.Job.LeaseUntil == nil || renewed.Record.TaskID != record.TaskID {
		t.Fatalf("renew = %#v, %v", renewed, err)
	}
	lease = renewed
	updatedRecord := lease.Record
	updatedRecord.Request.Title = "checkpointed"
	checkpointed, err := repository.ApplyCreation(t.Context(), lease, creationUpdate{
		Disposition: creationCheckpoint, Step: "resolved", Checkpoint: json.RawMessage(`{"resolved":true}`),
		Record: &updatedRecord, ExpectedRevision: updatedRecord.Revision,
	})
	if err != nil {
		t.Fatal(err)
	}
	if checkpointed.Record.Revision != 2 || checkpointed.Record.Request.Title != "checkpointed" || checkpointed.Job.State != creationJobLeased || checkpointed.Job.Step != "resolved" {
		t.Fatalf("unexpected checkpoint: %#v", checkpointed)
	}

	staleLease := lease
	staleLease.Job.LeaseToken = "stale-token"
	staleRecord := checkpointed.Record
	if _, err = repository.ApplyCreation(t.Context(), staleLease, creationUpdate{
		Disposition: creationComplete, Step: "ready", Record: &staleRecord, ExpectedRevision: staleRecord.Revision,
	}); !errors.Is(err, errCreationLeaseLost) {
		t.Fatalf("stale lease was not fenced: %v", err)
	}

	lease.Record = checkpointed.Record
	lease.Job = checkpointed.Job
	if _, err = pool.Exec(t.Context(), "UPDATE task_creation_jobs SET lease_until=clock_timestamp()-interval '1 second' WHERE run_id=$1", lease.Job.RunID); err != nil {
		t.Fatal(err)
	}
	reclaimed, err := repository.ClaimCreation(t.Context(), creationClaimRequest{WorkerID: "worker-b", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if reclaimed.Job.Attempts != 2 || reclaimed.Job.LeaseToken == lease.Job.LeaseToken || reclaimed.Record.Revision != checkpointed.Record.Revision {
		t.Fatalf("expired lease was not reclaimed with a new fence: %#v", reclaimed)
	}
	oldRecord := lease.Record
	if _, err = repository.ApplyCreation(t.Context(), lease, creationUpdate{
		Disposition: creationComplete, Step: "ready", Record: &oldRecord, ExpectedRevision: oldRecord.Revision,
	}); !errors.Is(err, errCreationLeaseLost) {
		t.Fatalf("expired worker committed after reclaim: %v", err)
	}
	completedRecord := reclaimed.Record
	completedRecord.Request.Title = "completed"
	completed, err := repository.ApplyCreation(t.Context(), reclaimed, creationUpdate{
		Disposition: creationComplete, Step: "ready", Checkpoint: json.RawMessage(`{"ready":true}`),
		Record: &completedRecord, ExpectedRevision: completedRecord.Revision,
	})
	if err != nil {
		t.Fatal(err)
	}
	if completed.Job.State != creationJobSucceeded || completed.Job.CompletedAt == nil || completed.Record.Revision != 3 || completed.Record.Request.Title != "completed" {
		t.Fatalf("unexpected completion: %#v", completed)
	}
	if _, err = repository.RenewCreation(t.Context(), reclaimed, time.Minute); !errors.Is(err, errCreationLeaseLost) {
		t.Fatalf("completed lease was renewable: %v", err)
	}
}

func TestPostgresTaskCreationConcurrentClaimSkipsLockedJobs(t *testing.T) {
	repository, _, workspaceID := newPostgresCreationFixture(t, "skip-locked")
	const workers = 4
	for index := 0; index < workers; index++ {
		request := CreateRequest{
			WorkspaceID: workspaceID, CreatedByUserID: "user-skip-locked", Title: fmt.Sprintf("job-%d", index),
		}
		hash, err := creationRequestSHA256(request)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = repository.AcceptCreation(t.Context(), creationAcceptRequest{
			Record: persistedRecord{
				TaskID: fmt.Sprintf("task-skip-locked-%d-%s", index, workspaceID), WorkspaceID: workspaceID,
				SandboxID: fmt.Sprintf("sandbox-skip-locked-%d-%s", index, workspaceID), Request: request,
			},
			RunID: fmt.Sprintf("run-skip-locked-%d-%s", index, workspaceID), IdempotencyKey: fmt.Sprintf("idem-skip-locked-%d", index),
			RequestSHA256: hash, InitialStep: "accepted",
		}); err != nil {
			t.Fatal(err)
		}
	}
	claims := make(chan creationLease, workers)
	errorsSeen := make(chan error, workers)
	var group sync.WaitGroup
	for index := 0; index < workers; index++ {
		group.Add(1)
		go func(index int) {
			defer group.Done()
			lease, err := repository.ClaimCreation(t.Context(), creationClaimRequest{WorkerID: fmt.Sprintf("worker-%d", index), LeaseTTL: time.Minute})
			if err != nil {
				errorsSeen <- err
				return
			}
			claims <- lease
		}(index)
	}
	group.Wait()
	close(claims)
	close(errorsSeen)
	for err := range errorsSeen {
		t.Fatalf("concurrent Claim failed: %v", err)
	}
	seen := map[string]struct{}{}
	for lease := range claims {
		if lease.Record.TaskID != lease.Job.TaskID || lease.Job.LeaseToken == "" {
			t.Fatalf("claim did not carry its authoritative aggregate: %#v", lease)
		}
		if _, duplicate := seen[lease.Job.RunID]; duplicate {
			t.Fatalf("job %s was claimed by multiple workers", lease.Job.RunID)
		}
		seen[lease.Job.RunID] = struct{}{}
	}
	if len(seen) != workers {
		t.Fatalf("claimed jobs=%d want=%d", len(seen), workers)
	}
}

func TestPostgresTaskCreationCancellationFencesClaimAndRejectsLiveLease(t *testing.T) {
	repository, _, workspaceID := newPostgresCreationFixture(t, "cancel")
	accept := func(taskID, runID, idempotencyKey string) {
		t.Helper()
		request := CreateRequest{WorkspaceID: workspaceID, CreatedByUserID: "user-cancel", Title: taskID}
		hash, err := creationRequestSHA256(request)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = repository.AcceptCreation(t.Context(), creationAcceptRequest{
			Record: persistedRecord{
				TaskID: taskID, WorkspaceID: workspaceID, SandboxID: "sandbox-" + taskID,
				Request: request, Creation: CreationState{RunID: runID, Status: CreationQueued, Step: CreationAccepted},
			},
			RunID: runID, IdempotencyKey: idempotencyKey, RequestSHA256: hash, InitialStep: string(CreationAccepted),
		}); err != nil {
			t.Fatal(err)
		}
	}

	queuedTaskID := "task-cancel-queued-" + workspaceID
	accept(queuedTaskID, "run-cancel-queued-"+workspaceID, "idem-cancel-queued")
	canceled, err := repository.CancelCreation(t.Context(), creationCancelRequest{WorkspaceID: workspaceID, TaskID: queuedTaskID})
	if err != nil || canceled.Job.State != creationJobCanceled || canceled.Job.CompletedAt == nil {
		t.Fatalf("CancelCreation() = %#v, %v", canceled, err)
	}
	if _, err = repository.ClaimCreation(t.Context(), creationClaimRequest{WorkerID: "worker-after-cancel", LeaseTTL: time.Minute}); !errors.Is(err, errCreationJobUnavailable) {
		t.Fatalf("canceled job was claimable: %v", err)
	}

	leasedTaskID := "task-cancel-leased-" + workspaceID
	accept(leasedTaskID, "run-cancel-leased-"+workspaceID, "idem-cancel-leased")
	if _, err = repository.ClaimCreation(t.Context(), creationClaimRequest{WorkerID: "worker-live", LeaseTTL: time.Minute}); err != nil {
		t.Fatal(err)
	}
	if _, err = repository.CancelCreation(t.Context(), creationCancelRequest{WorkspaceID: workspaceID, TaskID: leasedTaskID}); !errors.Is(err, errCreationRunning) {
		t.Fatalf("CancelCreation() error = %v, want %v", err, errCreationRunning)
	}
}

func TestPostgresTaskCreationRetryAndPermanentFailure(t *testing.T) {
	repository, pool, workspaceID := newPostgresCreationFixture(t, "failure")
	record := persistedRecord{
		TaskID: "task-failure-" + workspaceID, WorkspaceID: workspaceID, SandboxID: "sandbox-failure-" + workspaceID,
		Request:  CreateRequest{WorkspaceID: workspaceID, CreatedByUserID: "user-failure", Title: "failure test"},
		Creation: CreationState{RunID: "run-failure-" + workspaceID, Status: CreationQueued, Step: CreationAccepted},
	}
	hash, err := creationRequestSHA256(record.Request)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repository.AcceptCreation(t.Context(), creationAcceptRequest{
		Record: record, RunID: "run-failure-" + workspaceID, IdempotencyKey: "idem-failure", RequestSHA256: hash, InitialStep: "accepted",
	}); err != nil {
		t.Fatal(err)
	}
	lease, err := repository.ClaimCreation(t.Context(), creationClaimRequest{WorkerID: "worker-a", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	retryRecord := lease.Record
	retryRecord.Request.Title = "retry scheduled"
	retryAt := time.Now().Add(time.Hour)
	retried, err := repository.ApplyCreation(t.Context(), lease, creationUpdate{
		Disposition: creationRetry, Step: "resolve-model", Record: &retryRecord, ExpectedRevision: retryRecord.Revision,
		RetryAt: retryAt, FailureCode: "model_unavailable", FailureMessage: "temporary outage",
	})
	if err != nil {
		t.Fatal(err)
	}
	if retried.Job.State != creationJobQueued || retried.Job.LeaseToken != "" || retried.Job.FailureCode != "model_unavailable" || retried.Record.Revision != 2 {
		t.Fatalf("unexpected retry transition: %#v", retried)
	}
	if _, err = repository.ClaimCreation(t.Context(), creationClaimRequest{WorkerID: "worker-b", LeaseTTL: time.Minute}); !errors.Is(err, errCreationJobUnavailable) {
		t.Fatalf("future retry was claimable: %v", err)
	}
	if _, err = pool.Exec(t.Context(), "UPDATE task_creation_jobs SET available_at=clock_timestamp()-interval '1 second' WHERE run_id=$1", retried.Job.RunID); err != nil {
		t.Fatal(err)
	}
	reclaimed, err := repository.ClaimCreation(t.Context(), creationClaimRequest{WorkerID: "worker-b", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	failedRecord := reclaimed.Record
	failedRecord.Request.Title = "permanently failed"
	failedRecord.Creation.Status = CreationFailed
	failedRecord.Creation.Failure = &persistedCreationFailure{Code: "model_invalid", Message: "configured model was removed"}
	failed, err := repository.ApplyCreation(t.Context(), reclaimed, creationUpdate{
		Disposition: creationFail, Step: "resolve-model", Record: &failedRecord, ExpectedRevision: failedRecord.Revision,
		FailureCode: "model_invalid", FailureMessage: "configured model was removed",
	})
	if err != nil {
		t.Fatal(err)
	}
	if failed.Job.State != creationJobFailed || failed.Job.CompletedAt == nil || failed.Job.FailureCode != "model_invalid" || failed.Record.Revision != 3 {
		t.Fatalf("unexpected failure transition: %#v", failed)
	}
	if _, err = repository.ClaimCreation(t.Context(), creationClaimRequest{WorkerID: "worker-c", LeaseTTL: time.Minute}); !errors.Is(err, errCreationJobUnavailable) {
		t.Fatalf("terminal failure was claimable: %v", err)
	}
	manual, err := repository.RetryCreation(t.Context(), creationRetryRequest{WorkspaceID: workspaceID, TaskID: record.TaskID})
	if err != nil {
		t.Fatal(err)
	}
	if manual.Record.TaskID != record.TaskID || manual.Record.SandboxID != record.SandboxID || manual.Job.RunID != "run-failure-"+workspaceID || manual.Job.State != creationJobQueued || manual.Record.Creation.Status != CreationQueued || manual.Record.Creation.Failure != nil {
		t.Fatalf("unexpected manual retry: %#v", manual)
	}
}

func newPostgresCreationFixture(t *testing.T, name string) (*PostgresRepository, *pgxpool.Pool, string) {
	t.Helper()
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	repository, err := NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	suffix := fmt.Sprintf("%s-%x", name, time.Now().UnixNano())
	workspaceID := "ws-" + suffix
	if _, err = pool.Exec(t.Context(), "INSERT INTO workspaces(id,name,is_public,created_at,updated_at,organization_id) VALUES($1,$2,false,now(),now(),'00000000-0000-4000-8000-000000000001')", workspaceID, workspaceID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM workspaces WHERE id=$1", workspaceID)
	})
	return repository, pool, workspaceID
}
