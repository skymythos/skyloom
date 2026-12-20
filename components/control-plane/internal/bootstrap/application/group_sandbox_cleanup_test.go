package application

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupmaterials"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
)

type applicationCleanupBodies struct {
	groupIMDiskBodies
	failProgress bool
}

func (b *applicationCleanupBodies) Delete(_ context.Context, key string) error {
	return os.RemoveAll(filepath.Join(string(b.groupIMDiskBodies), key))
}

func (b *applicationCleanupBodies) DeleteGroupExecutionContent(_ context.Context, id string) error {
	if b.failProgress {
		return errors.New("storage unavailable")
	}
	return os.RemoveAll(filepath.Join(string(b.groupIMDiskBodies), "org", "group-progress", id))
}
func (b *applicationCleanupBodies) DeleteGroupWorkContent(_ context.Context, id string) error {
	return os.RemoveAll(filepath.Join(string(b.groupIMDiskBodies), "org", "work-reports", id))
}
func (b *applicationCleanupBodies) DeleteGroupContent(_ context.Context, id string) error {
	return os.RemoveAll(filepath.Join(string(b.groupIMDiskBodies), "org", "groupchats", id))
}

func newApplicationGroupCleaner(t *testing.T, f *groupExecutionFixture) (groupSandboxCleaner, *applicationCleanupBodies) {
	t.Helper()
	store := f.x.receipts.(postgresGroupExecutions)
	bodies := &applicationCleanupBodies{groupIMDiskBodies: store.bodies.(groupIMDiskBodies)}
	service, err := groups.New(t.Context(), store.pool, bodies)
	if err != nil {
		t.Fatal(err)
	}
	works, err := collaborationrun.NewPostgresRepository(store.pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = works.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	reports := nativereport.Postgres{Pool: store.pool}
	if err = reports.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	materials := &groupmaterials.Service{Pool: store.pool, Bodies: bodies}
	if err = materials.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return groupSandboxCleaner{pool: store.pool, groups: service, materials: materials, works: works, reports: reports, bodies: bodies}, bodies
}

func TestGroupSandboxCleanerIncludesEarlyIntakeAndKeepsRetryScope(t *testing.T) {
	t.Parallel()
	f := newGroupExecutionFixture(t)
	cleaner, bodies := newApplicationGroupCleaner(t, f)
	_, err := cleaner.pool.Exec(t.Context(), `INSERT INTO fusion_work_intakes(execution_id,invocation_id,owner_id,workspace_id,conversation_id,scope) VALUES('early-execution','early-invocation',$1,$2,'conversation',jsonb_build_object('GroupID',$3::text))`, f.p.SubjectID, f.q.WorkspaceID, f.g.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"org/group-progress/early-execution/orphan", "org/group-progress/other-execution/retained", "org/knowledge/private/retained"} {
		if _, err = bodies.Put(t.Context(), key, []byte("content"), "text/plain"); err != nil {
			t.Fatal(err)
		}
	}
	if err = cleaner.DeleteGroupData(t.Context(), f.g.ID); !errors.Is(err, groups.ErrForbidden) {
		t.Fatalf("cleanup without disbanding: %v", err)
	}
	if _, err = cleaner.pool.Exec(t.Context(), `INSERT INTO fusion_group_dissolutions(group_id) VALUES($1)`, f.g.ID); err != nil {
		t.Fatal(err)
	}
	bodies.failProgress = true
	if err = cleaner.DeleteGroupData(t.Context(), f.g.ID); err == nil {
		t.Fatal("object failure hidden")
	}
	scope, err := cleaner.scope(t.Context(), f.g.ID)
	if err != nil || len(scope.executions) != 1 || scope.executions[0] != "early-execution" {
		t.Fatalf("retry scope lost: %+v %v", scope, err)
	}
	bodies.failProgress = false
	if err = cleaner.DeleteGroupData(t.Context(), f.g.ID); err != nil {
		t.Fatal(err)
	}
	if err = cleaner.DeleteGroupData(t.Context(), f.g.ID); err != nil {
		t.Fatalf("cleanup replay: %v", err)
	}
	if _, err = bodies.Get(t.Context(), "org/group-progress/early-execution/orphan", 100); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("orphan retained: %v", err)
	}
	for _, key := range []string{"org/group-progress/other-execution/retained", "org/knowledge/private/retained"} {
		if _, err = bodies.Get(t.Context(), key, 100); err != nil {
			t.Fatalf("unrelated body removed: %s %v", key, err)
		}
	}
	var remaining int
	if err = cleaner.pool.QueryRow(t.Context(), `SELECT count(*) FROM fusion_work_intakes`).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("intake retained: %d %v", remaining, err)
	}
}
