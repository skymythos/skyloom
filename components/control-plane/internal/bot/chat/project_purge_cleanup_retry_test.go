package workspaceagent_test

import (
	"fmt"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	environment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
)

func seedProjectPurgeCleanupRecords(t *testing.T, f projectPurgeFixture) *environment.PostgresStore {
	t.Helper()
	v := dispatchTestRecord("cleanup-retry")
	v.Operation.UserID, v.Operation.WorkspaceID, v.Operation.ProjectID = f.p.SubjectID, f.q.WorkspaceID, "p"
	if _, err := f.db.CreateDispatch(t.Context(), v); err != nil {
		t.Fatal(err)
	}
	store := &environment.PostgresStore{Pool: f.db.PoolForTest()}
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := store.Bind(t.Context(), f.p.SubjectID, "conversation", "main", environment.Binding{WorkspaceID: f.q.WorkspaceID}); err != nil {
		t.Fatal(err)
	}
	return store
}

func requireProjectPurgeCleanupRolledBack(t *testing.T, f projectPurgeFixture, store *environment.PostgresStore) {
	t.Helper()
	requireNoProjectPurgeTombstone(t, f)
	if !f.runner.missing || f.runner.receipt == nil {
		t.Fatal("Runner did not retain completed local receipt")
	}
	if _, err := f.db.GetDispatch(t.Context(), "cleanup-retry"); err != nil {
		t.Fatalf("failed cleanup partially deleted dispatch index: %v", err)
	}
	if _, exists, err := store.Get(t.Context(), f.p.SubjectID, "conversation", "main"); err != nil || !exists {
		t.Fatalf("failed cleanup partially deleted source binding: exists=%v err=%v", exists, err)
	}
}

func TestProjectPurgeLegacyReplacementRollsBackAndReplaysRunnerReceipt(t *testing.T) {
	f := newProjectPurgeFixture(t, "purge-legacy-cleanup-retry")
	store := seedProjectPurgeCleanupRecords(t, f)
	seedLegacyProjectPurge(t, f, "failed")
	oldDigest := workspaceagent.DispatchHashForTest([]any{f.q.IdempotencyKey, f.q.ExpectedRevision, "name"})
	f.runner.project.Revision++
	f.q.ExpectedRevision++
	f.q.IdempotencyKey = "fresh-after-upgrade"
	_, err := f.db.PoolForTest().Exec(t.Context(), `CREATE FUNCTION deny_legacy_cleanup() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'cleanup unavailable'; END $$; CREATE TRIGGER deny_legacy_cleanup BEFORE DELETE ON execution_environment_bindings FOR EACH STATEMENT EXECUTE FUNCTION deny_legacy_cleanup()`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.app.ProjectOperation(t.Context(), f.p, f.q); err == nil {
		t.Fatal("reported complete while legacy cleanup failed")
	}
	var digest, state string
	if err := f.db.PoolForTest().QueryRow(t.Context(), `SELECT request_sha256,state FROM workspace_agent_project_purges`).Scan(&digest, &state); err != nil || digest != oldDigest || state != "failed" {
		t.Fatalf("failed cleanup replaced legacy tombstone: digest=%s state=%s err=%v", digest, state, err)
	}
	if _, err := f.db.GetDispatch(t.Context(), "cleanup-retry"); err != nil {
		t.Fatalf("failed cleanup deleted dispatch: %v", err)
	}
	if _, exists, err := store.Get(t.Context(), f.p.SubjectID, "conversation", "main"); err != nil || !exists {
		t.Fatalf("failed cleanup deleted source: exists=%v err=%v", exists, err)
	}
	if _, err := f.db.PoolForTest().Exec(t.Context(), `DROP TRIGGER deny_legacy_cleanup ON execution_environment_bindings`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.app.ProjectOperation(t.Context(), f.p, f.q); err != nil {
		t.Fatalf("same request could not recover legacy cleanup: %v", err)
	}
	var ids []string
	if err := f.db.PoolForTest().QueryRow(t.Context(), `SELECT request_sha256,state,conversation_ids FROM workspace_agent_project_purges`).Scan(&digest, &state, &ids); err != nil || digest == oldDigest || state != "completed" || len(ids) != 2 {
		t.Fatalf("legacy cleanup did not converge: digest=%s state=%s ids=%v err=%v", digest, state, ids, err)
	}
}
func TestProjectPurgeCleanupFailureReplaysStableRunnerReceipt(t *testing.T) {
	for _, stage := range []struct{ name, action, table string }{
		{"indexes", "DELETE", "workspace_agent_project_dispatches"},
		{"sources", "DELETE", "execution_environment_bindings"},
		{"tombstone", "UPDATE", "workspace_agent_project_purges"},
	} {
		t.Run(stage.name, func(t *testing.T) {
			f := newProjectPurgeFixture(t, "purge-cleanup-retry")
			store := seedProjectPurgeCleanupRecords(t, f)
			statement := fmt.Sprintf(`CREATE FUNCTION deny_purge_cleanup() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'cleanup unavailable'; END $$; CREATE TRIGGER deny_purge_cleanup BEFORE %s ON %s FOR EACH STATEMENT EXECUTE FUNCTION deny_purge_cleanup()`, stage.action, stage.table)
			if _, err := f.db.PoolForTest().Exec(t.Context(), statement); err != nil {
				t.Fatal(err)
			}
			if _, err := f.app.ProjectOperation(t.Context(), f.p, f.q); err == nil {
				t.Fatal("reported complete while central cleanup failed")
			}
			requireProjectPurgeCleanupRolledBack(t, f, store)
			if _, err := f.db.PoolForTest().Exec(t.Context(), `DROP TRIGGER deny_purge_cleanup ON `+stage.table); err != nil {
				t.Fatal(err)
			}
			if _, err := f.app.ProjectOperation(t.Context(), f.p, f.q); err != nil {
				t.Fatalf("same request could not finish metadata cleanup: %v", err)
			}
			var ids []string
			if err := f.db.PoolForTest().QueryRow(t.Context(), `SELECT conversation_ids FROM workspace_agent_project_purges`).Scan(&ids); err != nil || len(ids) != 2 {
				t.Fatalf("stable source IDs lost: %v %v", ids, err)
			}
		})
	}
}
