package nativereport

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/jackc/pgx/v5/pgconn"
)

type cleanupDiskBodies struct {
	diskBodies
	failure error
}

func (b *cleanupDiskBodies) DeleteGroupWorkContent(_ context.Context, root string) error {
	if b.failure != nil {
		return b.failure
	}
	return os.RemoveAll(filepath.Join(b.root, "org", "work-reports", root))
}

func TestGroupCleanupPostgresRetainsJournalAndRetriesBodies(t *testing.T) {
	f := newReportFixture(t)
	bodies := &cleanupDiskBodies{diskBodies: f.service.Bodies.(diskBodies)}
	f.service.Bodies = bodies
	if _, err := f.service.Publish(t.Context(), f.scope, f.input); err != nil {
		t.Fatal(err)
	}
	orphan := "org/work-reports/" + f.scope.RootID + "/orphan"
	if err := f.store.WriteBody(t.Context(), f.scope, orphan, func() error {
		_, err := bodies.Put(t.Context(), orphan, []byte("not committed to reports"), "text/plain")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	private := "org/work-reports/private-root/private"
	if _, err := bodies.Put(t.Context(), private, []byte("private source"), "text/plain"); err != nil {
		t.Fatal(err)
	}
	confirmReportCleanupGroup(t, f)
	bodies.failure = errors.New("storage offline")
	if err := f.store.DeleteGroupData(t.Context(), f.scope.GroupID, bodies); !errors.Is(err, bodies.failure) {
		t.Fatalf("object failure hidden: %v", err)
	}
	assertCleanupTableCount(t, f, "fusion_work_reports", 1)
	assertCleanupTableCount(t, f, "fusion_work_report_objects", 2)
	bodies.failure = nil
	if err := f.store.DeleteGroupData(t.Context(), f.scope.GroupID, bodies); err != nil {
		t.Fatal(err)
	}
	assertCleanupTableCount(t, f, "fusion_work_reports", 0)
	assertCleanupTableCount(t, f, "fusion_work_report_objects", 0)
	if _, err := bodies.Get(t.Context(), orphan, 100); !os.IsNotExist(err) {
		t.Fatalf("orphan report body remains: %v", err)
	}
	if body, err := bodies.Get(t.Context(), private, 100); err != nil || string(body) != "private source" {
		t.Fatalf("private source removed: %q %v", body, err)
	}
	if err := f.store.DeleteGroupData(t.Context(), f.scope.GroupID, bodies); err != nil {
		t.Fatalf("cleanup replay failed: %v", err)
	}
}

func TestGroupCleanupPostgresBodyLockAndLateWrites(t *testing.T) {
	f := newReportFixture(t)
	entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		finished <- f.store.WriteBody(t.Context(), f.scope, "org/work-reports/"+f.scope.RootID+"/pending", func() error {
			close(entered)
			<-release
			return nil
		})
	}()
	select {
	case <-entered:
	case err := <-finished:
		t.Fatalf("body never started: %v", err)
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	}
	_, lockErr := f.store.Pool.Exec(t.Context(), `SELECT id FROM fusion_group_chats WHERE id=$1 FOR UPDATE NOWAIT`, f.scope.GroupID)
	close(release)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	var pgErr *pgconn.PgError
	if !errors.As(lockErr, &pgErr) || pgErr.Code != "55P03" {
		t.Fatalf("body did not hold dissolution group lock: %v", lockErr)
	}
	confirmReportCleanupGroup(t, f)
	if err := f.store.WriteBody(t.Context(), f.scope, "org/work-reports/"+f.scope.RootID+"/late", func() error {
		t.Error("late Put resurrected report content")
		return nil
	}); err == nil {
		t.Fatal("dissolved group accepted a late body")
	}
	if err := f.store.Title(t.Context(), f.scope.RootID, "late title"); err == nil {
		t.Fatal("direct presentation write escaped group fence")
	}
	_, err := f.store.Pool.Exec(t.Context(), `INSERT INTO fusion_work_intakes(execution_id,invocation_id,owner_id,workspace_id,conversation_id,scope) VALUES('late','late','owner','ws','conv',jsonb_build_object('GroupID',$1::text))`, f.scope.GroupID)
	if err == nil {
		t.Fatal("rootless intake resurrected after dissolution")
	}
}

func TestGroupCleanupPostgresDoesNotFollowPrivateIntakeSource(t *testing.T) {
	f := newReportFixture(t)
	repo, err := collaborationrun.NewPostgresRepository(f.store.Pool)
	if err != nil {
		t.Fatal(err)
	}
	proof := collaborationrun.RootProof{OrganizationID: "org", WorkspaceID: "ws", OwnerUserID: "owner", ConversationID: "private", RootRequestKey: "private", ProofDigest: "private", Source: collaborationrun.SourceWebTurn, TurnID: "private", MessageID: "private", CoordinatorID: "coordinator", Project: collaborationrun.ProjectRef{Authority: collaborationrun.ProjectConversationWorkspace, ID: "private"}, Audience: collaborationrun.Audience{Kind: collaborationrun.AudienceDirect, ID: "owner"}}
	private, _, err := repo.OpenRoot(t.Context(), collaborationrun.OpenRootInput{BudgetMode: collaborationrun.BudgetNone, Proof: proof})
	if err != nil {
		t.Fatal(err)
	}
	if err = f.store.Title(t.Context(), private.ID, "private title"); err != nil {
		t.Fatal(err)
	}
	// 存量 intake 可引用私人源；GroupID 只能证明 intake 归属，不能证明源 root 可删除。
	_, err = f.store.Pool.Exec(t.Context(), `INSERT INTO fusion_work_intakes(execution_id,invocation_id,root_id,owner_id,workspace_id,conversation_id,scope) VALUES('source-ref','source-ref',$1,'owner','ws','private',jsonb_build_object('GroupID',$2::text))`, private.ID, f.scope.GroupID)
	if err != nil {
		t.Fatal(err)
	}
	confirmReportCleanupGroup(t, f)
	err = f.store.DeleteGroupData(t.Context(), f.scope.GroupID, cleanupContentFunc(func(_ context.Context, root string) error {
		if root == private.ID {
			t.Error("private source content selected for deletion")
		}
		return nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	var title string
	if err = f.store.Pool.QueryRow(t.Context(), `SELECT title FROM fusion_work_presentations WHERE root_id=$1`, private.ID).Scan(&title); err != nil || title != "private title" {
		t.Fatalf("private presentation removed: %q %v", title, err)
	}
	assertCleanupTableCount(t, f, "fusion_work_intakes", 0)
}

func TestGroupCleanupPostgresRequiresConfirmedDissolution(t *testing.T) {
	f := newReportFixture(t)
	if _, err := f.store.CollectGroupScope(t.Context(), f.scope.GroupID); !errors.Is(err, collaborationrun.ErrForbidden) {
		t.Fatalf("live group was eligible for cleanup: %v", err)
	}
}

func confirmReportCleanupGroup(t *testing.T, f reportFixture) {
	t.Helper()
	tx, err := f.store.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err = tx.Exec(t.Context(), `SELECT id FROM fusion_group_chats WHERE id=$1 FOR UPDATE`, f.scope.GroupID); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(t.Context(), `INSERT INTO fusion_group_dissolutions(group_id) VALUES($1)`, f.scope.GroupID); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func assertCleanupTableCount(t *testing.T, f reportFixture, table string, expected int) {
	t.Helper()
	var count int
	if err := f.store.Pool.QueryRow(t.Context(), "SELECT count(*) FROM "+table).Scan(&count); err != nil || count != expected {
		t.Fatalf("%s rows=%d expected=%d error=%v", table, count, expected, err)
	}
}
