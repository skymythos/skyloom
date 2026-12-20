package remotetask

import (
	"errors"
	"testing"
	"time"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestPostgresCreationReplacementJournalIsFencedAndDurable(t *testing.T) {
	repository, _, workspaceID := newPostgresCreationFixture(t, "recovery-journal")
	record := persistedRecord{TaskID: "task-" + workspaceID, WorkspaceID: workspaceID, SandboxID: "old-" + workspaceID, Request: CreateRequest{WorkspaceID: workspaceID, CreatedByUserID: "00000000-0000-4000-8000-000000000002"}, RuntimeGeneration: 1}
	hash, err := creationRequestSHA256(record.Request)
	if err != nil {
		t.Fatal(err)
	}
	_, err = repository.AcceptCreation(t.Context(), creationAcceptRequest{Record: record, RunID: "run-" + workspaceID, IdempotencyKey: "replace", RequestSHA256: hash, InitialStep: string(CreationProvisioning)})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.ClaimCreation(t.Context(), creationClaimRequest{WorkerID: "recovery-test", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	replacement := lease.Record
	replacement.CreationRuntimeHistory = []persistedCreationRuntime{{Sandbox: sandbox.Handle{ID: "test:old", TaskID: record.SandboxID}, RuntimeGeneration: 1, Reason: "bootstrap_credentials_expired", ReplacedAt: time.Now().UTC()}}
	replacement.SandboxID = "new-" + workspaceID
	replacement.RuntimeGeneration = 2
	replacement.CreationBootstrapExpiresAt = time.Now().UTC().Add(time.Minute)
	replacement.CreationStartRejected = false
	result, err := repository.ApplyCreation(t.Context(), lease, creationUpdate{Disposition: creationCheckpoint, Step: string(CreationProvisioning), Record: &replacement, ExpectedRevision: replacement.Revision})
	if err != nil {
		t.Fatal(err)
	}
	got, err := repository.Get(t.Context(), record.TaskID)
	if err != nil || got.SandboxID != replacement.SandboxID || len(got.CreationRuntimeHistory) != 1 || got.CreationRuntimeHistory[0].Sandbox.TaskID != record.SandboxID || got.CreationRuntimeHistory[0].Retired || !got.CreationBootstrapExpiresAt.Equal(replacement.CreationBootstrapExpiresAt) {
		t.Fatalf("replacement journal lost after reload: %v", err)
	}
	stale := lease
	stale.Job.LeaseToken = "lost-worker"
	got.CreationRuntimeHistory[0].Retired = true
	_, err = repository.ApplyCreation(t.Context(), stale, creationUpdate{Disposition: creationCheckpoint, Step: string(CreationProvisioning), Record: &got, ExpectedRevision: result.Record.Revision})
	if !errors.Is(err, errCreationLeaseLost) {
		t.Fatalf("stale worker could retire replacement: %v", err)
	}
}
