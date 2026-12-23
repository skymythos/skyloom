package remotetask

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestPostgresTaskEmployeeLearningTerminalLeaseAndRecovery(t *testing.T) {
	repository, pool, workspaceID := newPostgresCreationFixture(t, "employee-learning")
	taskID := "task-" + workspaceID
	owner := "00000000-0000-4000-8000-000000000002"
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM task_orchestration_records WHERE task_id=$1", taskID)
	})
	record, err := repository.Create(t.Context(), persistedRecord{TaskID: taskID, WorkspaceID: workspaceID, SandboxID: "sandbox-" + workspaceID, ActiveExecutionGeneration: 1, Request: CreateRequest{CreatedByUserID: owner, Title: "Verify learning"}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	record.TerminalAt = &now
	snapshot := TaskSnapshot{TaskID: taskID, WorkspaceID: workspaceID, CreatedByUserID: owner, ExecutionGeneration: 1, Status: TaskFailed, Title: "Verify learning"}
	if _, err = repository.SaveTerminalWithLearning(t.Context(), record, record.Revision+1, snapshot, nil); !errors.Is(err, errRecordConflict) {
		t.Fatalf("stale terminal save: %v", err)
	}
	if refs, err := repository.ClaimTaskEmployeeLearning(t.Context(), 1, time.Minute); err != nil || len(refs) != 0 {
		t.Fatalf("stale save leaked reference: %+v %v", refs, err)
	}
	saved, err := repository.SaveTerminalWithLearning(t.Context(), record, record.Revision, snapshot, nil)
	if err != nil || saved.Revision != record.Revision+1 {
		t.Fatalf("terminal save: %+v %v", saved, err)
	}
	if _, err = repository.SaveTerminalWithLearning(t.Context(), record, record.Revision, snapshot, nil); !errors.Is(err, errRecordConflict) {
		t.Fatalf("duplicate save: %v", err)
	}
	frozen, err := repository.TaskLearningSnapshot(t.Context(), workspaceID, taskID, 1)
	if err != nil || frozen.TaskID != taskID || frozen.Status != TaskFailed {
		t.Fatalf("frozen snapshot: %+v %v", frozen, err)
	}
	var hasInline bool
	if err = pool.QueryRow(t.Context(), "SELECT payload ? 'finalSnapshot' FROM task_orchestration_records WHERE task_id=$1", taskID).Scan(&hasInline); err != nil || hasInline {
		t.Fatalf("record payload grew: inline=%v err=%v", hasInline, err)
	}
	first, err := repository.ClaimTaskEmployeeLearning(t.Context(), 1, time.Minute)
	if err != nil || len(first) != 1 || first[0].TaskID != taskID || first[0].UserID != owner {
		t.Fatalf("first claim: %+v %v", first, err)
	}
	if duplicate, err := repository.ClaimTaskEmployeeLearning(t.Context(), 1, time.Minute); err != nil || len(duplicate) != 0 {
		t.Fatalf("live lease was stolen: %+v %v", duplicate, err)
	}
	if _, err = pool.Exec(t.Context(), "UPDATE task_employee_learning_refs SET lease_until=clock_timestamp()-interval '1 second' WHERE task_id=$1", taskID); err != nil {
		t.Fatal(err)
	}
	second, err := repository.ClaimTaskEmployeeLearning(t.Context(), 1, time.Minute)
	if err != nil || len(second) != 1 || second[0].LeaseToken == first[0].LeaseToken {
		t.Fatalf("expired lease not recovered: %+v %v", second, err)
	}
	if err = repository.CompleteTaskEmployeeLearning(t.Context(), first[0]); !errors.Is(err, errRecordConflict) {
		t.Fatalf("stale lease completed: %v", err)
	}
	if err = repository.RetryTaskEmployeeLearning(t.Context(), second[0], 0); err != nil {
		t.Fatal(err)
	}
	third, err := repository.ClaimTaskEmployeeLearning(t.Context(), 1, time.Minute)
	if err != nil || len(third) != 1 || third[0].Attempts != 1 {
		t.Fatalf("retry claim: %+v %v", third, err)
	}
	if err = repository.CompleteTaskEmployeeLearning(t.Context(), third[0]); err != nil {
		t.Fatal(err)
	}
	if again, err := repository.ClaimTaskEmployeeLearning(t.Context(), 1, time.Minute); err != nil || len(again) != 0 {
		t.Fatalf("completed reference reappeared: %+v %v", again, err)
	}
	// A later execution must not replace the original frozen generation.
	saved.TerminalAt = nil
	saved.ActiveExecutionGeneration = 2
	saved, err = repository.Save(t.Context(), saved, saved.Revision)
	if err != nil {
		t.Fatal(err)
	}
	saved.TerminalAt = &now
	snapshot.ExecutionGeneration = 2
	snapshot.Status = TaskCompleted
	if _, err = repository.SaveTerminalWithLearning(t.Context(), saved, saved.Revision, snapshot, nil); err != nil {
		t.Fatal(err)
	}
	history, err := repository.HistoricalTaskLearningSnapshots(t.Context(), workspaceID)
	if err != nil || len(history) != 2 || history[0].ExecutionGeneration != 1 || history[0].Status != TaskFailed || history[1].ExecutionGeneration != 2 || history[1].Status != TaskCompleted {
		t.Fatalf("terminal history lost prior generation: %+v %v", history, err)
	}
}

func TestPostgresTerminalNotificationSurvivesRestartAndAckLoss(t *testing.T) {
	db, pool, ws := newPostgresCreationFixture(t, "terminal-notification")
	ctx := t.Context()
	rec, err := db.Create(ctx, persistedRecord{TaskID: "task-" + ws, WorkspaceID: ws, SandboxID: "sb-" + ws, ActiveExecutionGeneration: 1, Request: CreateRequest{CreatedByUserID: "owner", Title: "original"}})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	rec.TerminalAt = &at
	snap := TaskSnapshot{TaskID: rec.TaskID, WorkspaceID: ws, CreatedByUserID: "owner", Title: "frozen title", ExecutionGeneration: 1, Status: TaskFailed}
	if _, err = db.SaveTerminalWithLearning(ctx, rec, rec.Revision+1, snap, nil); !errors.Is(err, errRecordConflict) {
		t.Fatalf("stale save: %v", err)
	}
	if d, e := db.claimTerminalNotification(ctx); e != nil || d.id != "" {
		t.Fatalf("uncommitted notification: %+v %v", d, e)
	}
	if _, err = db.SaveTerminalWithLearning(ctx, rec, rec.Revision, snap, nil); err != nil {
		t.Fatal(err)
	}
	first, err := db.claimTerminalNotification(ctx)
	if err != nil || !first.current || first.event.Title != snap.Title || first.event.SourceKey == "" {
		t.Fatalf("initial delivery: %+v %v", first, err)
	}
	replica, err := NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if d, e := replica.claimTerminalNotification(ctx); e != nil || d.id != "" {
		t.Fatalf("live lease: %+v %v", d, e)
	}
	expire := func() {
		t.Helper()
		if _, e := pool.Exec(ctx, "UPDATE task_terminal_notifications SET available_at=clock_timestamp()-interval '1 second'"); e != nil {
			t.Fatal(e)
		}
	}
	expire()
	attempts := 0
	deliver := func(_ context.Context, e TaskTerminalNotification) error {
		attempts++
		if e != first.event {
			t.Fatal("changed delivery identity or payload")
		}
		if attempts == 1 {
			return errors.New("notification unavailable")
		}
		return nil
	}
	if ok, e := deliverTerminalNotification(ctx, replica, deliver); e != nil || !ok {
		t.Fatal("delivery", ok, e)
	}
	if err = db.settleTerminalNotification(ctx, first, true); !errors.Is(err, errRecordConflict) {
		t.Fatalf("stale acknowledgement: %v", err)
	}
	expire()
	if ok, e := deliverTerminalNotification(ctx, replica, deliver); e != nil || !ok {
		t.Fatal("redelivery", ok, e)
	}
	if ok, e := deliverTerminalNotification(ctx, db, deliver); e != nil || ok || attempts != 2 {
		t.Fatalf("completed repeat: %v %v %d", ok, e, attempts)
	}
}
