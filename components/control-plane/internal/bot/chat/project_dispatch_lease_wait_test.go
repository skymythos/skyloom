package workspaceagent_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/jackc/pgx/v5"
)

func awaitDispatchProjectLock(t *testing.T, ctx context.Context, repo *workspaceagent.PostgresRepository, holder uint32) time.Time {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var started time.Time
		err := repo.PoolForTest().QueryRow(ctx, `SELECT xact_start FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND wait_event='advisory' AND $1=ANY(pg_blocking_pids(pid))`, holder).Scan(&started)
		if err == nil {
			return started
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
			t.Fatalf("saveDispatch did not wait for project lock: %v", ctx.Err())
		case <-ticker.C:
		}
	}
}

func claimedProjectDispatch(t *testing.T, repo *workspaceagent.PostgresRepository, user, workspace string) workspaceagent.DispatchRecordForTest {
	t.Helper()
	value := dispatchTestRecord("lease-lock-wait")
	value.Operation.UserID, value.Operation.WorkspaceID = user, workspace
	if _, err := repo.CreateDispatch(t.Context(), value); err != nil {
		t.Fatal(err)
	}
	lease, err := repo.ClaimDispatch(t.Context(), time.Now(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return lease
}

func TestProjectDispatchLeaseExpiryWhileWaitingForMetadataLock(t *testing.T) {
	repo, _, workspace, user := newPostgresFixture(t, "dispatch-lock-expiry")
	lease := claimedProjectDispatch(t, repo, user, workspace)
	var original string
	if err := repo.PoolForTest().QueryRow(t.Context(), `SELECT document::text FROM workspace_agent_project_dispatches WHERE id=$1`, lease.Operation.ID).Scan(&original); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	tx, err := repo.PoolForTest().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if err = workspaceagent.LockProjectMutation(ctx, tx, workspaceagent.ProjectScope(user, workspace, lease.Operation.ProjectID)); err != nil {
		t.Fatal(err)
	}
	var holder uint32
	if err = tx.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&holder); err != nil {
		t.Fatal(err)
	}
	lease.Operation.Phase = "settled"
	done := make(chan error, 1)
	go func() {
		_, saveErr := repo.SaveDispatch(ctx, lease, lease.Operation.Revision, lease.Fence, true)
		done <- saveErr
	}()
	result := sync.OnceValue(func() error { return <-done })
	defer func() { cancel(); _ = tx.Rollback(context.Background()); _ = result() }()
	started := awaitDispatchProjectLock(t, ctx, repo, holder)
	// 确保租约晚于 save 事务开始、早于放锁后的 UPDATE；无需等待实际时间流逝。
	var expired time.Time
	if err = repo.PoolForTest().QueryRow(ctx, `UPDATE workspace_agent_project_dispatches SET lease_until=clock_timestamp() WHERE id=$1 RETURNING lease_until`, lease.Operation.ID).Scan(&expired); err != nil {
		t.Fatal(err)
	}
	if !expired.After(started) {
		t.Fatalf("lease did not cross transaction start: started=%v expired=%v", started, expired)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err = result(); !errors.Is(err, workspaceagent.ErrLeaseLost) {
		t.Fatalf("expired worker saved after project lock wait: %v", err)
	}
	var document string
	var revision, fence uint64
	if err = repo.PoolForTest().QueryRow(ctx, `SELECT document::text,revision,fence FROM workspace_agent_project_dispatches WHERE id=$1`, lease.Operation.ID).Scan(&document, &revision, &fence); err != nil || document != original || revision != lease.Operation.Revision || fence != lease.Fence {
		t.Fatalf("expired save changed document/revision/fence: revision=%d fence=%d err=%v", revision, fence, err)
	}
}
