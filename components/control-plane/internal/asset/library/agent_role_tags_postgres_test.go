package assetlibrary_test

import (
	"context"
	"errors"
	"testing"
	"time"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresAgentRoleTagsPersistAndMigrateOnce(t *testing.T) {
	pool, migration := newAgentRoleTagTestPool(t)
	store := assetlibrary.NewPostgresAgentRoleTagStore(pool)

	initial, err := store.ListAgentRoleTags(t.Context())
	if err != nil || len(initial) != 4 {
		t.Fatalf("initial = %+v, err=%v", initial, err)
	}

	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	created, err := store.CreateAgentRoleTag(t.Context(), assetlibrary.AgentRoleTag{
		ID:        "ops-expert",
		Label:     "Ops Expert",
		Builtin:   false,
		Revision:  1,
		UpdatedBy: "admin",
		CreatedAt: now,
		UpdatedAt: now,
	})
	if err != nil || created.SortOrder != 50 {
		t.Fatalf("created = %+v, err=%v", created, err)
	}

	if _, err = store.CreateAgentRoleTag(t.Context(), assetlibrary.AgentRoleTag{
		ID:        "ops-expert-2",
		Label:     "  ops expert ",
		Builtin:   false,
		Revision:  1,
		UpdatedBy: "admin",
		CreatedAt: now,
		UpdatedAt: now,
	}); !errors.Is(err, assetlibrary.ErrNameExists) {
		t.Fatalf("duplicate label err = %v, want ErrNameExists", err)
	}

	renamed, err := store.SaveAgentRoleTag(t.Context(), "architect", "系统架构师", 1, "admin", now.Add(time.Minute))
	if err != nil || !renamed.Builtin || !renamed.Customized || renamed.Revision != 2 || renamed.Label != "系统架构师" {
		t.Fatalf("renamed = %+v, err=%v", renamed, err)
	}
	if _, err = store.SaveAgentRoleTag(t.Context(), "architect", "stale", 1, "admin", now); !errors.Is(err, assetlibrary.ErrRevisionConflict) {
		t.Fatalf("stale save err = %v, want ErrRevisionConflict", err)
	}
	if _, err = store.SaveAgentRoleTag(t.Context(), "missing", "missing", 1, "admin", now); !errors.Is(err, assetlibrary.ErrNotFound) {
		t.Fatalf("missing save err = %v, want ErrNotFound", err)
	}

	if err = store.DeleteAgentRoleTag(t.Context(), "tester", 99); !errors.Is(err, assetlibrary.ErrRevisionConflict) {
		t.Fatalf("stale delete err = %v, want ErrRevisionConflict", err)
	}
	if err = store.DeleteAgentRoleTag(t.Context(), "tester", 1); err != nil {
		t.Fatalf("delete builtin err = %v", err)
	}
	if err = store.DeleteAgentRoleTag(t.Context(), "missing", 0); !errors.Is(err, assetlibrary.ErrNotFound) {
		t.Fatalf("missing delete err = %v, want ErrNotFound", err)
	}

	// 重启重复执行迁移不能把已删除的内置角色复活，也不能重置已改名内置角色的展示名。
	if _, err = pool.Exec(t.Context(), migration); err != nil {
		t.Fatalf("rerun migration err = %v", err)
	}
	after, err := store.ListAgentRoleTags(t.Context())
	if err != nil || len(after) != 4 {
		t.Fatalf("after migration rerun = %+v, err=%v", after, err)
	}
	for _, item := range after {
		if item.ID == "tester" {
			t.Fatalf("deleted builtin tag resurrected: %+v", item)
		}
		if item.ID == "architect" && (item.Label != "系统架构师" || !item.Customized) {
			t.Fatalf("renamed builtin tag reset: %+v", item)
		}
	}
}

func newAgentRoleTagTestPool(t *testing.T) (*pgxpool.Pool, string) {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	body, err := assetlibrary.MigrationFiles.ReadFile("migrations/011_agent_role_tags.sql")
	if err != nil {
		t.Fatal(err)
	}
	migration := string(body)
	for range 2 {
		if _, err := pool.Exec(t.Context(), migration); err != nil {
			t.Fatal(err)
		}
	}
	return pool, migration
}
