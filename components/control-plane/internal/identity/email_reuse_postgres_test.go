package identity_test

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

// 还原升级前的全表 UNIQUE(email) 和存量墓碑，确保新迁移真实释放旧邮箱。
func TestPostgresDeletedEmailReuseUpgrade(t *testing.T) {
	pool, repo, err := identity.OpenPostgres(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(t.Context(), `DROP INDEX users_undeleted_email_unique; ALTER TABLE users ADD CONSTRAINT users_email_key UNIQUE(email)`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	old := identity.User{ID: "00000000-0000-4000-8000-000000000202", Email: "legacy@example.com", DisplayName: "Legacy", Status: identity.UserActive, CreatedAt: now, UpdatedAt: now}
	if err := repo.CreateUser(t.Context(), old); err != nil {
		t.Fatal(err)
	}
	old, err = repo.FindUserByID(t.Context(), old.ID)
	if err != nil {
		t.Fatal(err)
	}
	old.Status, old.DeletedAt, old.DeletedBy = identity.UserDeleted, &now, old.ID
	if _, err := repo.SaveUser(t.Context(), old, old.Revision); err != nil {
		t.Fatal(err)
	}
	current := old
	current.ID, current.Status = "00000000-0000-4000-8000-000000000203", identity.UserActive
	if err := repo.CreateUser(t.Context(), current); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("legacy constraint must reproduce same-email failure: %v", err)
	}
	if err := repo.Migrate(t.Context()); err != nil {
		t.Fatalf("upgrade existing tombstone: %v", err)
	}
	if err := repo.CreateUser(t.Context(), current); err != nil {
		t.Fatalf("upgrade must allow replacement with original email: %v", err)
	}
	for _, status := range []identity.UserStatus{identity.UserActive, identity.UserSuspended, identity.UserDeactivated} {
		if _, err := pool.Exec(t.Context(), `UPDATE users SET status=$2 WHERE id=$1`, current.ID, status); err != nil {
			t.Fatal(err)
		}
		duplicate := current
		duplicate.ID, duplicate.Email = "00000000-0000-4000-8000-000000000204", strings.ToUpper(current.Email)
		if err := repo.CreateUser(t.Context(), duplicate); !errors.Is(err, identity.ErrConflict) {
			t.Fatalf("%s email must remain case-insensitively unique: %v", status, err)
		}
	}
	if err := repo.Migrate(t.Context()); err != nil {
		t.Fatalf("migration must replay with tombstone and replacement: %v", err)
	}
}

func TestConcurrentEmailCreationRemainsUnique(t *testing.T) {
	t.Run("memory", func(t *testing.T) { testConcurrentEmailCreation(t, identitytest.NewMemoryRepository()) })
	t.Run("postgres", func(t *testing.T) {
		pool, repo, err := identity.OpenPostgres(t.Context(), pgtest.Isolated(t))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool.Close)
		testConcurrentEmailCreation(t, repo)
	})
}

// 绕过应用层预检查直接并发写入，确认仓库约束仍只允许一个账号占用邮箱。
func testConcurrentEmailCreation(t *testing.T, repo identity.Repository) {
	t.Helper()
	start := make(chan struct{})
	results := make(chan error, 2)
	var workers sync.WaitGroup
	for i, id := range []string{"00000000-0000-4000-8000-000000000205", "00000000-0000-4000-8000-000000000206"} {
		workers.Go(func() {
			<-start
			email := []string{"race@example.com", "RACE@example.com"}[i]
			now := time.Now().UTC()
			results <- repo.CreateUser(t.Context(), identity.User{ID: id, Email: email, DisplayName: "Concurrent", Status: identity.UserActive, CreatedAt: now, UpdatedAt: now})
		})
	}
	close(start)
	workers.Wait()
	close(results)
	successes, conflicts := 0, 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, identity.ErrConflict):
			conflicts++
		default:
			t.Fatalf("unexpected concurrent creation error: %v", err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("concurrent creation successes=%d conflicts=%d", successes, conflicts)
	}
}
