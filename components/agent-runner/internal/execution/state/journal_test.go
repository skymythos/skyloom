package state

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	run "github.com/SkyMythos-ai/fusion-harness/contracts/execution/run/v1"
)

func journalFixture(t *testing.T) (*Store, run.Fence) {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	value, err := s.EnsureRun(t.Context(), run.Run{Fence: run.Fence{RunID: "run", ExecutionGeneration: 1, RuntimeGeneration: 1}, WorkspaceID: "workspace", Kind: "agents", PlanDigest: "digest", Status: "running", Projection: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	fence, err := s.AcquireWriter(t.Context(), value.RunID, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	return s, fence
}

func TestAttemptJournalFencesOldWriterAndCommitsProjection(t *testing.T) {
	s, fence := journalFixture(t)
	project := func(value run.Run) (json.RawMessage, error) { return json.Marshal(value.Attempts) }
	attempt, err := s.BeginAttempt(t.Context(), fence, "node", "model", project)
	if err != nil {
		t.Fatal(err)
	}
	if attempt.ID == "" || attempt.Number != 1 {
		t.Fatal(attempt)
	}
	before, err := s.GetRun(t.Context(), "run")
	if err != nil {
		t.Fatal(err)
	}
	var projected []run.Attempt
	if json.Unmarshal(before.Projection, &projected) != nil || len(projected) != 1 || projected[0].Status != "running" {
		t.Fatal(string(before.Projection))
	}
	newer, err := s.AcquireWriter(t.Context(), "run", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.FinishAttempt(t.Context(), fence, attempt.ID, "succeeded", json.RawMessage(`{}`), "", project); !errors.Is(err, ErrStaleWriter) {
		t.Fatalf("late completion: %v", err)
	}
	interrupted, err := s.InterruptRun(t.Context(), newer, project)
	if err != nil {
		t.Fatal(err)
	}
	if interrupted.Attempts[0].Status != "unknown" || run.RecoveryFor(interrupted).CanResume {
		t.Fatal(interrupted)
	}
	if _, _, err = s.AdvanceRun(t.Context(), newer, 2, "resume", false, project); !errors.Is(err, ErrUnsafeRecovery) {
		t.Fatal(err)
	}
}

func TestProjectionFailureRollsBackAttemptAndSequence(t *testing.T) {
	s, fence := journalFixture(t)
	before, _ := s.GetRun(t.Context(), "run")
	failure := errors.New("projection failed")
	if _, err := s.BeginAttempt(t.Context(), fence, "node", "model", func(run.Run) (json.RawMessage, error) { return nil, failure }); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	after, _ := s.GetRun(t.Context(), "run")
	events, _ := s.JournalEvents(t.Context(), "run", before.Sequence)
	if len(after.Attempts) != 0 || after.Sequence != before.Sequence || len(events) != 0 {
		t.Fatal("partial attempt committed")
	}
	attempt, err := s.BeginAttempt(t.Context(), fence, "node", "model", nil)
	if err != nil || attempt.Number != 1 {
		t.Fatalf("attempt=%+v err=%v", attempt, err)
	}
}

func TestSafeRecoveryReusesEvidenceAndCommandReceipt(t *testing.T) {
	s, fence := journalFixture(t)
	attempt, err := s.BeginAttempt(t.Context(), fence, "done", "model", nil)
	if err != nil {
		t.Fatal(err)
	}
	completed, err := s.FinishAttempt(t.Context(), fence, attempt.ID, "succeeded", json.RawMessage(`{"value":"kept"}`), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	duplicate, err := s.FinishAttempt(t.Context(), fence, attempt.ID, "succeeded", json.RawMessage(`{"value":"kept"}`), "", nil)
	if err != nil || duplicate.Sequence != completed.Sequence {
		t.Fatalf("duplicate appended event: %v", err)
	}
	if _, err = s.CheckpointRun(t.Context(), fence, "failed", "run.interrupted", nil); err != nil {
		t.Fatal(err)
	}
	next, nextFence, err := s.AdvanceRun(t.Context(), fence, 2, "command", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	replay, replayFence, err := s.AdvanceRun(t.Context(), fence, 2, "command", false, nil)
	if err != nil || replay.Sequence != next.Sequence || replayFence != nextFence {
		t.Fatalf("recovery replay: %+v %v", replay, err)
	}
	fresh, err := s.BeginAttempt(t.Context(), nextFence, "pending", "model", nil)
	if err != nil || fresh.Generation != 2 {
		t.Fatalf("attempt=%+v err=%v", fresh, err)
	}
	if next.Attempts[0].ID != attempt.ID || next.Attempts[0].Generation != 1 {
		t.Fatal("successful ancestor identity changed")
	}
}

func TestWorkflowCheckpointAndCommandReceiptAreAtomicAndFenced(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, err = s.EnsureRun(t.Context(), run.Run{Fence: run.Fence{RunID: "task", ExecutionGeneration: 1, RuntimeGeneration: 1}, WorkspaceID: "workspace", Kind: "workflow", PlanDigest: "digest", Status: "running"})
	if err != nil {
		t.Fatal(err)
	}
	fence, err := s.AcquireWriter(t.Context(), "task", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.BeginInbox(t.Context(), "scope", "command", "fingerprint")
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithCommandReceipt(context.Background(), CommandReceipt{Scope: "scope", Key: "command", Fingerprint: "fingerprint"})
	snapshot := dagrun.Snapshot{TaskID: "task", WorkspaceID: "workspace", Status: dagrun.TaskRunning, ExecutionGeneration: 1, RuntimeGeneration: 1, WorkNodes: []dagrun.StageSnapshot{{ID: "node", Attempt: 1, Generation: 1, Status: dagrun.StageRunning}}}
	_, next, err := s.RecordSnapshotFenced(ctx, fence, snapshot, nil, true, []dagrun.Event{{TaskID: "task", Type: "stage.running"}})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.AbortInbox(t.Context(), "scope", "command", "fingerprint"); err != nil {
		t.Fatal(err)
	}
	receipt, err := s.BeginInbox(t.Context(), "scope", "command", "fingerprint")
	if err != nil || receipt.Result != InboxInProgress || len(receipt.AppliedSnapshot) == 0 || receipt.AppliedGeneration != 1 {
		t.Fatalf("receipt=%+v err=%v", receipt, err)
	}
	snapshot.ExecutionGeneration = 2
	snapshot.WorkNodes[0].Attempt = 2
	snapshot.WorkNodes[0].Generation = 2
	_, newFence, err := s.RecordSnapshotFenced(t.Context(), next, snapshot, nil, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if newFence.ExecutionGeneration != 2 {
		t.Fatal(newFence)
	}
	if _, _, err = s.RecordSnapshotFenced(t.Context(), next, snapshot, nil, true, nil); !errors.Is(err, ErrStaleWriter) {
		t.Fatalf("old generation accepted: %v", err)
	}
	if _, err = s.AppendEventFenced(t.Context(), next, dagrun.Event{TaskID: "task", Type: "late"}); !errors.Is(err, ErrStaleWriter) {
		t.Fatal(err)
	}
}

func TestArchivedCommandReceiptsRepairReservationWithoutDowngrade(t *testing.T) {
	s, _ := journalFixture(t)
	ctx := t.Context()
	if _, err := s.BeginInbox(ctx, "scope", "command", "fp"); err != nil {
		t.Fatal(err)
	}
	snapshot, _ := json.Marshal(dagrun.Snapshot{TaskID: "task", ExecutionGeneration: 1})
	record := CommandRecord{Scope: "scope", Key: "command", Fingerprint: "fp", Status: "completed", ResponseJSON: []byte(`{"ok":true}`), AppliedSnapshot: snapshot, AppliedGeneration: 1}
	if err := s.ImportCommandReceipts(ctx, []CommandRecord{record}); err != nil {
		t.Fatal(err)
	}
	records, err := s.ExportCommandReceipts(ctx, "task")
	if err != nil || len(records) != 1 || records[0].Status != "completed" {
		t.Fatalf("records=%+v err=%v", records, err)
	}
	stale := record
	stale.Status = "processing"
	stale.ResponseJSON = nil
	if err = s.ImportCommandReceipts(ctx, []CommandRecord{stale}); err != nil {
		t.Fatal(err)
	}
	records, err = s.ExportCommandReceipts(ctx, "task")
	if err != nil || records[0].Status != "completed" || string(records[0].ResponseJSON) != string(record.ResponseJSON) {
		t.Fatalf("receipt downgraded: %+v %v", records, err)
	}
	conflict := record
	conflict.AppliedSnapshot = []byte(`{"taskId":"other","executionGeneration":1}`)
	if err = s.ImportCommandReceipts(ctx, []CommandRecord{conflict}); !errors.Is(err, ErrRunConflict) {
		t.Fatalf("conflict: %v", err)
	}
}
