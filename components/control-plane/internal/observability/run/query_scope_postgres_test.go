package observabilityrun_test

import (
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
	"testing"
	"time"
)

func TestPostgresTeamProjectFallback(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repo, err := observabilityrun.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(t.Context(), `CREATE TABLE task_orchestration_records (task_id text, workspace_id text, payload jsonb)`)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, r := range []observabilityrun.Run{
		{RunID: "legacy", TaskID: "legacy", WorkspaceID: "w", WorkloadKind: "workflow"},
		{RunID: "unclassified", TaskID: "unclassified", WorkspaceID: "w", ProjectID: "p"},
		{RunID: "missing-kind", TaskID: "missing-kind", WorkspaceID: "w", ProjectID: "p"},
		{RunID: "modern", TaskID: "modern", WorkspaceID: "w", ProjectID: "p", WorkloadKind: "workflow"},
		{RunID: "cross", TaskID: "cross", WorkspaceID: "w", WorkloadKind: "workflow"},
		{RunID: "unassigned", TaskID: "unassigned", WorkspaceID: "w", WorkloadKind: "workflow"},
		{RunID: "own", TaskID: "own", WorkspaceID: "w", ProjectID: "p", WorkloadKind: observabilityrun.WorkloadKindDevelopmentMachine, OwnerUserID: "me"},
		{RunID: "other", TaskID: "other", WorkspaceID: "w", ProjectID: "p", WorkloadKind: observabilityrun.WorkloadKindDevelopmentMachine, OwnerUserID: "other"},
	} {
		r.StartedAt = now
		r.IndexExpiresAt = now.Add(time.Hour)
		if _, err = repo.Upsert(t.Context(), r); err != nil {
			t.Fatal(err)
		}
	}
	_, err = pool.Exec(t.Context(), `UPDATE observability_runs SET payload = payload - 'workloadKind' WHERE run_id='missing-kind'`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(t.Context(), `INSERT INTO task_orchestration_records VALUES ('legacy','w','{"request":{"projectId":"p"}}'),('cross','other','{"request":{"projectId":"p"}}')`)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	count, err := repo.Query(t.Context(), observabilityrun.Query{WorkspaceID: "w", OwnerUserID: "me", ExcludePersonal: true, ProjectID: "p", From: now.Add(-time.Hour), To: now.Add(time.Hour)}, func(r observabilityrun.Run) error { got[r.RunID] = true; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if count != 2 || !got["legacy"] || !got["modern"] {
		t.Fatalf("count=%d got=%v", count, got)
	}
}
