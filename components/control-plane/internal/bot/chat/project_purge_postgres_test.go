package workspaceagent_test

import (
	"errors"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"testing"
)

func seedLegacyProjectPurge(t *testing.T, f projectPurgeFixture, state string) {
	t.Helper()
	digest := workspaceagent.DispatchHashForTest([]any{f.q.IdempotencyKey, f.q.ExpectedRevision, "name"})
	_, err := f.db.PoolForTest().Exec(t.Context(), `INSERT INTO workspace_agent_project_purges(user_id,workspace_id,project_id,request_sha256,state,failure_code) VALUES($1,$2,$3,$4,$5,'project.purge_incomplete')`, f.p.SubjectID, f.q.WorkspaceID, f.q.ProjectID, digest, state)
	if err != nil {
		t.Fatal(err)
	}
}

func TestProjectPurgeCentralQueueDoesNotReplaceRunnerActivityDecision(t *testing.T) {
	f := newProjectPurgeFixture(t, "purge-local-activity")
	v := dispatchTestRecord("pending")
	v.Operation.UserID, v.Operation.WorkspaceID, v.Operation.ProjectID = f.p.SubjectID, f.q.WorkspaceID, "p"
	v.Operation.Phase = "awaiting_approval"
	if _, err := f.db.CreateDispatch(t.Context(), v); err != nil {
		t.Fatal(err)
	}
	clone := projectClonePathRecord(f.q.WorkspaceID, f.p.SubjectID, "repo")
	clone.ProjectID = "p"
	if _, err := f.db.CreateRepositoryClone(t.Context(), clone, 20); err != nil {
		t.Fatal(err)
	}
	f.runner.notStartedReason = "active"
	if _, err := f.app.ProjectOperation(t.Context(), f.p, f.q); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("local activity refusal=%v", err)
	}
	requireNoProjectPurgeTombstone(t, f)
	f.runner.notStartedReason = ""
	if _, err := f.app.ProjectOperation(t.Context(), f.p, f.q); err != nil {
		t.Fatalf("stale central queue blocked locally idle purge: %v", err)
	}
	for _, table := range []string{"workspace_agent_project_dispatches", "workspace_agent_repository_clone_jobs"} {
		var count int
		if err := f.db.PoolForTest().QueryRow(t.Context(), "SELECT count(*) FROM "+table).Scan(&count); err != nil || count != 0 {
			t.Fatalf("%s cleanup count=%d err=%v", table, count, err)
		}
	}
}

func TestProjectPurgeCleanupFencesRecreationAndKeepsOtherProject(t *testing.T) {
	f := newProjectPurgeFixture(t, "purge-cleanup")
	for _, project := range []string{"p", "keep"} {
		v := dispatchTestRecord(project)
		v.Operation.UserID, v.Operation.WorkspaceID, v.Operation.ProjectID = f.p.SubjectID, f.q.WorkspaceID, project
		if _, err := f.db.CreateDispatch(t.Context(), v); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.app.ProjectOperation(t.Context(), f.p, f.q); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"workspace_agent_project_dispatches", "workspace_agent_project_work_items", "workspace_agent_project_workbenches", "workspace_agent_project_dispatch_events"} {
		var count int
		if err := f.db.PoolForTest().QueryRow(t.Context(), "SELECT count(*) FROM "+table).Scan(&count); err != nil || count != 1 {
			t.Fatalf("%s count=%d err=%v", table, count, err)
		}
	}
	v := dispatchTestRecord("late")
	v.Operation.UserID, v.Operation.WorkspaceID, v.Operation.ProjectID = f.p.SubjectID, f.q.WorkspaceID, "p"
	if _, err := f.db.CreateDispatch(t.Context(), v); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("late dispatch=%v", err)
	}
	if _, err := f.db.SaveDispatch(t.Context(), v, v.Operation.Revision, 0, true); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("late dispatch update=%v", err)
	}
	target := testWorkbenchTarget(f.q.WorkspaceID, f.p.SubjectID)
	target.Scope.ProjectID = "p"
	if err := f.db.RegisterWorkbenchForTest(t.Context(), target); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("workbench resurrection=%v", err)
	}
	if err := projectMetadataAdmission(t.Context(), f.db, workspaceagent.ProjectScope(f.p.SubjectID, f.q.WorkspaceID, "keep")); err != nil {
		t.Fatalf("other project blocked=%v", err)
	}
}

func TestProjectPurgeLegacyPendingCanFinish(t *testing.T) {
	for _, state := range []string{"purging", "failed"} {
		t.Run(state, func(t *testing.T) {
			f := newProjectPurgeFixture(t, "purge-legacy")
			seedLegacyProjectPurge(t, f, state)
			if _, err := f.app.ProjectOperation(t.Context(), f.p, f.q); err != nil {
				t.Fatalf("matching legacy request could not finish: %v", err)
			}
		})
	}
}

func TestProjectPurgeLegacyUnstartedRequestAllowsFreshRevision(t *testing.T) {
	for _, state := range []string{"purging", "failed"} {
		t.Run(state, func(t *testing.T) {
			f := newProjectPurgeFixture(t, "purge-legacy-recovery")
			store := seedProjectPurgeCleanupRecords(t, f)
			seedLegacyProjectPurge(t, f, state)
			f.runner.project.Revision++
			if _, err := f.app.ProjectOperation(t.Context(), f.p, f.q); !errors.Is(err, workspaceagent.ErrConflict) {
				t.Fatalf("stale local revision=%v", err)
			}
			if f.runner.accepted != "" {
				t.Fatal("stale request was accepted locally")
			}
			var originalDigest, originalState string
			if err := f.db.PoolForTest().QueryRow(t.Context(), `SELECT request_sha256,state FROM workspace_agent_project_purges`).Scan(&originalDigest, &originalState); err != nil || originalState != state || originalDigest != workspaceagent.DispatchHashForTest([]any{f.q.IdempotencyKey, f.q.ExpectedRevision, "name"}) {
				t.Fatalf("Runner refusal changed legacy metadata: digest=%s state=%s err=%v", originalDigest, originalState, err)
			}
			f.q.ExpectedRevision++
			f.q.IdempotencyKey = "fresh-after-upgrade"
			if _, err := f.app.ProjectOperation(t.Context(), f.p, f.q); err != nil {
				t.Fatalf("legacy metadata blocked fresh local purge: %v", err)
			}
			var digest, completed, failure string
			var ids []string
			err := f.db.PoolForTest().QueryRow(t.Context(), `SELECT request_sha256,state,failure_code,conversation_ids FROM workspace_agent_project_purges`).Scan(&digest, &completed, &failure, &ids)
			want := workspaceagent.DispatchHashForTest([]any{f.q.IdempotencyKey, f.q.ExpectedRevision, "name"})
			if err != nil || digest != want || completed != "completed" || failure != "" || len(ids) != 2 {
				t.Fatalf("legacy metadata not converged: digest=%s state=%s failure=%s ids=%v err=%v", digest, completed, failure, ids, err)
			}
			if _, err := f.db.GetDispatch(t.Context(), "cleanup-retry"); !errors.Is(err, workspaceagent.ErrNotFound) {
				t.Fatalf("dispatch index not cleaned: %v", err)
			}
			if _, exists, err := store.Get(t.Context(), f.p.SubjectID, "conversation", "main"); err != nil || exists {
				t.Fatalf("source binding not cleaned: exists=%v err=%v", exists, err)
			}
		})
	}
}

func TestProjectPurgeLocalAcceptedRequestStillOwnsIdempotency(t *testing.T) {
	f := newProjectPurgeFixture(t, "purge-local-idempotency")
	seedLegacyProjectPurge(t, f, "failed")
	if _, err := f.runner.CallProject(t.Context(), f.p.SubjectID, f.q); err != nil {
		t.Fatal(err)
	}
	changed := f.q
	changed.IdempotencyKey = "changed"
	if _, err := f.app.ProjectOperation(t.Context(), f.p, changed); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("local accepted intent replaced=%v", err)
	}
	if _, err := f.app.ProjectOperation(t.Context(), f.p, f.q); err != nil {
		t.Fatalf("local accepted request could not finish: %v", err)
	}
}
