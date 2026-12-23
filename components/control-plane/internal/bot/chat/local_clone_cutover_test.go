package workspaceagent_test

import (
	"context"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func requireLegacyCloneCutoverRefusal(t *testing.T, err error) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "55000" {
		t.Fatalf("unaware old worker escaped the database cutover guard: %v", err)
	}
}

func TestLegacyCloneCutoverFencesOldClaimBetweenSelectAndImport(t *testing.T) {
	pg, pool, ws, user := newPostgresFixture(t, "clone-cutover-select-claim")
	source := projectClonePathRecord(ws, user, "repo-1111111111111111/MyRepo")
	if _, err := pg.CreateRepositoryClone(t.Context(), source, 20); err != nil {
		t.Fatal(err)
	}
	attempts := 0
	transport := &legacyCloneTransport{beforeImport: func() {
		attempts++
		// 调用未带任何迁移条件的原生产 SQL；此处源 SELECT 已返回、本地尚未持久化。
		_, err := (workspaceagent.ProjectRepositoryCloneQueue{PostgresRepository: pg}).ClaimRepositoryClone(t.Context(), "old-worker", time.Hour, time.Now().UTC())
		requireLegacyCloneCutoverRefusal(t, err)
	}}
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: pg, Transport: transport})
	if err := repo.EnsureLegacyClonesForTest(t.Context(), user, ws); err != nil {
		t.Fatal(err)
	}
	if attempts != 1 || !transport.ready || len(transport.records) != 1 {
		t.Fatalf("barrier was not exercised: attempts=%d ready=%v records=%d", attempts, transport.ready, len(transport.records))
	}
	_, err := pg.CreateRepositoryClone(t.Context(), projectClonePathRecord(ws, user, "repo-2222222222222222/Other"), 20)
	requireLegacyCloneCutoverRefusal(t, err)
	var state string
	if err = pool.QueryRow(t.Context(), `SELECT state FROM workspace_agent_repository_clone_jobs WHERE id=$1`, source.ID).Scan(&state); err != nil || state != workspaceagent.RepositoryCloneQueued {
		t.Fatalf("old worker started Git during transfer: %s %v", state, err)
	}
}

func waitForCloneCutoverLock(ctx context.Context, pool *pgxpool.Pool, pid uint32) error {
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		var waiting bool
		err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_locks WHERE pid=$1 AND locktype='advisory' AND NOT granted)`, pid).Scan(&waiting)
		if err != nil {
			return err
		}
		if waiting {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func TestLegacyCloneCutoverFencesOldStatementSnapshotAfterLockWait(t *testing.T) {
	pg, pool, ws, user := newPostgresFixture(t, "clone-cutover-old-snapshot")
	source := projectClonePathRecord(ws, user, "repo-1111111111111111/MyRepo")
	if _, err := pg.CreateRepositoryClone(t.Context(), source, 20); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cutover, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cutover.Rollback(ctx) }()
	if _, err = cutover.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('repository-clone-cutover:' || $1,0))`, user); err != nil {
		t.Fatal(err)
	}
	old, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Release()
	oldPID := old.Conn().PgConn().PID()
	done := make(chan error, 1)
	go func() {
		_, claimErr := old.Exec(ctx, `UPDATE workspace_agent_repository_clone_jobs SET state='running',lease_owner='unaware-old-worker',lease_until=now()+interval '1 hour' WHERE id=$1 AND state='queued'`, source.ID)
		done <- claimErr
		close(done)
	}()
	defer func() { cancel(); <-done }()
	if err = waitForCloneCutoverLock(ctx, pool, oldPID); err != nil {
		cancel()
		<-done
		t.Fatal(err)
	}
	// 旧 UPDATE 已取 statement snapshot 并阻塞于用户锁，再提交迁移事实。
	if _, err = cutover.Exec(ctx, `INSERT INTO workspace_agent_repository_clone_cutovers(user_id) VALUES($1)`, user); err != nil {
		t.Fatal(err)
	}
	if err = cutover.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	requireLegacyCloneCutoverRefusal(t, <-done)
}
