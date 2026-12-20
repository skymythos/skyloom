package userstate

import (
	"sync"
	"testing"
	"time"

	workspaceschema "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/schema/workspace"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func notificationPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := workspaceschema.Migrate(t.Context(), pool); err != nil {
			t.Fatal(err)
		}
	}
	for _, user := range []string{"00000000-0000-4000-8000-000000000201", "00000000-0000-4000-8000-000000000202"} {
		if _, err := pool.Exec(t.Context(), `INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,'Notification test','active','fixture',now(),now())`, user, user+"@example.test"); err != nil {
			t.Fatal(err)
		}
	}
	for _, workspace := range []string{"workspace-notification-a", "workspace-notification-b"} {
		if _, err := pool.Exec(t.Context(), `INSERT INTO workspaces(id,name,is_public,created_at,updated_at,organization_id) VALUES($1,'Notification test',false,now(),now(),'00000000-0000-4000-8000-000000000001')`, workspace); err != nil {
			t.Fatal(err)
		}
	}
	return pool
}

// 同一来源的并发重投依赖数据库唯一索引原子合并；已读与创建时间必须保持首次写入的事实。
func TestPostgresNotificationSourceKeyConcurrentUpsert(t *testing.T) {
	pool := notificationPool(t)
	repository, err := NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	const userA = "00000000-0000-4000-8000-000000000201"
	const userB = "00000000-0000-4000-8000-000000000202"
	const workspaceA = "workspace-notification-a"
	const workspaceB = "workspace-notification-b"
	createdAt := time.Date(2026, 9, 29, 1, 0, 0, 0, time.UTC)
	base := Notification{ID: "notification-first", UserID: userA, WorkspaceID: workspaceA, SourceKey: "delivery-1", Target: &NotificationTarget{Kind: "item", ID: "item-1", WorkspaceID: workspaceA}, Kind: "approval", Title: "初始", CreatedAt: createdAt}
	first, err := repository.UpsertNotification(t.Context(), base)
	if err != nil {
		t.Fatal(err)
	}
	readAt := createdAt.Add(time.Minute)
	if err := repository.MarkNotificationsRead(t.Context(), userA, workspaceA, []string{first.ID}, readAt); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan Notification, 12)
	errors := make(chan error, 12)
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			value := base
			value.ID = "notification-retry-" + string(rune('a'+i))
			value.Title = "更新"
			value.Detail = "重投"
			value.CreatedAt = createdAt.Add(2 * time.Minute)
			saved, saveErr := repository.UpsertNotification(t.Context(), value)
			results <- saved
			errors <- saveErr
		}()
	}
	wg.Wait()
	close(results)
	close(errors)
	for err := range errors {
		if err != nil {
			t.Fatal(err)
		}
	}
	for value := range results {
		if value.ID != first.ID || !value.CreatedAt.Equal(createdAt) || value.ReadAt == nil || !value.ReadAt.Equal(readAt) || value.Title != "更新" {
			t.Fatalf("重复投递结果不稳定: %#v", value)
		}
	}
	for _, scope := range []struct{ id, user, workspace string }{{"other-user", userB, workspaceA}, {"other-workspace", userA, workspaceB}} {
		value := base
		value.ID, value.UserID, value.WorkspaceID = scope.id, scope.user, scope.workspace
		value.Target = nil
		if _, err := repository.UpsertNotification(t.Context(), value); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"legacy-a", "legacy-b"} {
		value := base
		value.ID, value.SourceKey, value.Target = id, "", nil
		if err := repository.SaveNotification(t.Context(), value); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM workspace_notifications WHERE user_id=$1 AND workspace_id=$2`, userA, workspaceA).Scan(&count); err != nil || count != 3 {
		t.Fatalf("同一 scope 应有来源通知加两条旧通知: count=%d err=%v", count, err)
	}
	listed, err := repository.ListNotifications(t.Context(), userA, workspaceA)
	if err != nil || len(listed) != 3 || listed[0].Target == nil && listed[1].Target == nil && listed[2].Target == nil {
		t.Fatalf("通知列表丢失类型化目标: %#v %v", listed, err)
	}
}
