package remotetask

import (
	"errors"
	"testing"
	"time"
)

func TestPostgresLearningCredentialBlockPreservesReferenceAndLeaseFence(t *testing.T) {
	repo, pool, workspace := newPostgresCreationFixture(t, "learning-credential")
	id, owner := "task-"+workspace, "00000000-0000-4000-8000-000000000002"
	if _, err := repo.Create(t.Context(), persistedRecord{TaskID: id, WorkspaceID: workspace, SandboxID: "sandbox-" + workspace, ActiveExecutionGeneration: 1, Request: CreateRequest{CreatedByUserID: owner}}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), "INSERT INTO task_employee_learning_refs(task_id,execution_generation,workspace_id,user_id) VALUES($1,1,$2,$3)", id, workspace, owner); err != nil {
		t.Fatal(err)
	}
	claimed, err := repo.ClaimTaskEmployeeLearning(t.Context(), 1, time.Minute)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claim %+v %v", claimed, err)
	}
	stale := claimed[0]
	stale.LeaseToken = "stale"
	if err = repo.BlockTaskEmployeeLearning(t.Context(), stale); !errors.Is(err, errRecordConflict) {
		t.Fatal(err)
	}
	if err = repo.BlockTaskEmployeeLearning(t.Context(), claimed[0]); err != nil {
		t.Fatal(err)
	}
	if err = repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if next, err := repo.ClaimTaskEmployeeLearning(t.Context(), 1, time.Minute); err != nil || len(next) != 0 {
		t.Fatalf("blocked reference was retried: %+v %v", next, err)
	}
	blocked, err := repo.BlockedTaskEmployeeLearning(t.Context())
	if err != nil || len(blocked) != 1 || blocked[0].UserID != owner {
		t.Fatalf("blocked reference %+v %v", blocked, err)
	}
	var reason string
	var attempts int
	if err = pool.QueryRow(t.Context(), "SELECT failure_code,attempts FROM task_employee_learning_refs WHERE task_id=$1", id).Scan(&reason, &attempts); err != nil || reason != "learning.personal_credential_required" || attempts != 0 {
		t.Fatalf("reason=%s attempts=%d err=%v", reason, attempts, err)
	}
	if err = repo.ResumeTaskEmployeeLearning(t.Context(), blocked[0]); err != nil {
		t.Fatal(err)
	}
	if next, err := repo.ClaimTaskEmployeeLearning(t.Context(), 1, time.Minute); err != nil || len(next) != 1 || next[0].TaskID != id || next[0].LeaseToken == claimed[0].LeaseToken {
		t.Fatalf("resume did not retain source and renew lease: %+v %v", next, err)
	}
}
