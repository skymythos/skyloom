package notification

import (
	"context"
	"errors"
	"testing"
	"time"
)

// 强制终止专用 LISTEN 后旧消费者必须得到故障；新连接建立后可继续通过提交唤醒。
// 只终止本测试独立数据库中的专用 listener，不影响其他实例或业务连接。
func TestPostgresListenerReconnectAndAccessRevocation(t *testing.T) {
	pool := notificationPool(t)
	service := serviceFor(t, pool, Options{})
	sub, err := service.Subscribe(t.Context(), scopeA)
	if err != nil {
		t.Fatal(err)
	}
	execSQL(t, pool, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname=current_database() AND application_name='fusion-console-state-listener'`)
	select {
	case update := <-sub.Updates:
		if update.Err == nil {
			t.Fatal("listener failure hidden")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("listener failure not propagated")
	}
	deadline, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		var count int
		if err = pool.QueryRow(deadline, `SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND application_name='fusion-console-state-listener'`).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count == 1 {
			break
		}
		select {
		case <-ticker.C:
		case <-deadline.Done():
			t.Fatal("listener not restored")
		}
	}
	next, err := service.Subscribe(t.Context(), scopeA)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if err = service.Observe(t.Context(), scopeA, "chat.projects", "after-reconnect"); err != nil {
		t.Fatal(err)
	}
	awaitVersion(t, next, "chat.projects", "1")
	execSQL(t, pool, `DELETE FROM workspace_memberships WHERE user_id=$1`, userA)
	execSQL(t, pool, `SELECT pg_notify('fusion_console_state','')`)
	select {
	case update := <-next.Updates:
		if !errors.Is(update.Err, ErrForbidden) {
			t.Fatalf("revoked member received %+v", update)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("access revocation not propagated")
	}
}

// Task 后台摘要权威在共享 workspace 表；回滚和仅 CAS/更新时间不会触发列表刷新。
func TestPostgresTaskSummaryBackgroundAndRollback(t *testing.T) {
	pool := notificationPool(t)
	service := serviceFor(t, pool, Options{})
	sub, err := service.Subscribe(t.Context(), Scope{UserID: userB, WorkspaceID: "w1"})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	if sub.Initial.Modes["tasks.summary"] != "notification" {
		t.Fatal(sub.Initial.Modes)
	}
	execSQL(t, pool, `INSERT INTO task_orchestration_records VALUES('task1','w1','active','{"listSnapshot":{"status":"running"}}',1,now())`)
	awaitVersion(t, sub, "tasks.summary", "1")
	execSQL(t, pool, `UPDATE task_orchestration_records SET payload='{"listSnapshot":{"status":"completed"}}',revision=2,updated_at=now() WHERE task_id='task1'`)
	awaitVersion(t, sub, "tasks.summary", "2")
	tx, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(t.Context(), `DELETE FROM task_orchestration_records WHERE task_id='task1'`); err != nil {
		t.Fatal(err)
	}
	if err = tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	execSQL(t, pool, `UPDATE task_orchestration_records SET revision=3,updated_at=now() WHERE task_id='task1'`)
	if got := readSnapshot(t, service, scopeA); got.Versions["tasks.summary"] != "2" {
		t.Fatal(got)
	}
	execSQL(t, pool, `DELETE FROM task_orchestration_records WHERE task_id='task1'`)
	awaitVersion(t, sub, "tasks.summary", "3")
}

// 共享开关撤销优先于仍在线外部 watcher 的 scope 模式，且迁移重放不能重新启用。
func TestPostgresSharedModeRevocation(t *testing.T) {
	pool := notificationPool(t)
	service := serviceFor(t, pool, Options{})
	sub, err := service.Subscribe(t.Context(), scopeA)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	if err = service.SetScopeModes(scopeA, map[string]string{"chat.projects": "notification"}); err != nil {
		t.Fatal(err)
	}
	if got := readSnapshot(t, service, scopeA); got.Modes["chat.projects"] != "notification" {
		t.Fatal(got)
	}
	if err = service.SetTopicEnabled(t.Context(), "chat.projects", false); err != nil {
		t.Fatal(err)
	}
	if got := readSnapshot(t, service, scopeA); got.Modes["chat.projects"] != "legacy" {
		t.Fatal(got)
	}
	if err = Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	if got := readSnapshot(t, service, scopeA); got.Modes["chat.projects"] != "legacy" {
		t.Fatal(got)
	}
	if err = service.SetTopicEnabled(t.Context(), "chat.projects", true); err != nil {
		t.Fatal(err)
	}
	if got := readSnapshot(t, service, scopeA); got.Modes["chat.projects"] != "notification" {
		t.Fatal(got)
	}
}
