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

func TestPostgresBuiltinPolicyPersistsCASAndAuditAtomically(t *testing.T) {
	pool := newBuiltinPolicyTestPool(t)
	store := assetlibrary.NewPostgresBuiltinMCPPolicyStore(pool)
	id := builtinFixture()[0].ID
	if _, err := store.GetBuiltinMCPPolicy(t.Context(), id); !errors.Is(err, assetlibrary.ErrNotFound) {
		t.Fatal(err)
	}
	policy := assetlibrary.BuiltinMCPPolicy{AssetID: id, Enabled: true, Revision: 1, UpdatedBy: "admin", UpdatedAt: time.Now().UTC()}
	if _, err := store.SaveBuiltinMCPPolicy(t.Context(), policy, 0); err != nil {
		t.Fatal(err)
	}
	restarted := assetlibrary.NewPostgresBuiltinMCPPolicyStore(pool)
	saved, err := restarted.GetBuiltinMCPPolicy(t.Context(), id)
	if err != nil || !saved.Enabled || saved.AllowedTools != nil || saved.Revision != 1 {
		t.Fatalf("saved=%+v,%v", saved, err)
	}
	if _, err := store.SaveBuiltinMCPPolicy(t.Context(), policy, 0); !errors.Is(err, assetlibrary.ErrRevisionConflict) {
		t.Fatal(err)
	}
	saved.Revision, saved.Enabled, saved.AllowedTools = 2, false, []string{}
	if _, err := store.SaveBuiltinMCPPolicy(t.Context(), saved, 1); err != nil {
		t.Fatal(err)
	}
	closed, err := restarted.GetBuiltinMCPPolicy(t.Context(), id)
	if err != nil || closed.Enabled || closed.AllowedTools == nil || closed.Revision != 2 {
		t.Fatalf("closed=%+v,%v", closed, err)
	}
	assertBuiltinPolicyAuditCount(t, pool, id, 2)
	// 人为审计约束失败必须回滚策略写入，不允许撤销与审计分离提交。
	if _, err := pool.Exec(t.Context(), `ALTER TABLE marketplace_builtin_mcp_policy_audit ADD CONSTRAINT reject_next_policy CHECK(revision<3)`); err != nil {
		t.Fatal(err)
	}
	closed.Revision, closed.Enabled = 3, true
	if _, err := store.SaveBuiltinMCPPolicy(t.Context(), closed, 2); err == nil {
		t.Fatal("audit failure accepted")
	}
	after, err := restarted.GetBuiltinMCPPolicy(t.Context(), id)
	if err != nil || after.Enabled || after.Revision != 2 {
		t.Fatalf("failed write committed=%+v,%v", after, err)
	}
	assertBuiltinPolicyAuditCount(t, pool, id, 2)
	if _, err := store.SaveBuiltinMCPPolicy(t.Context(), closed, 0); !errors.Is(err, assetlibrary.ErrRevisionConflict) {
		t.Fatal(err)
	}
	pool.Close()
	if _, err := store.GetBuiltinMCPPolicy(t.Context(), id); err == nil {
		t.Fatal("closed database returned success")
	}
	if _, err := store.SaveBuiltinMCPPolicy(t.Context(), closed, 2); err == nil {
		t.Fatal("closed database accepted write")
	}
}

func assertBuiltinPolicyAuditCount(t *testing.T, pool *pgxpool.Pool, id string, want int) {
	t.Helper()
	var count int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM marketplace_builtin_mcp_policy_audit WHERE asset_id=$1`, id).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != want {
		t.Fatalf("audit count=%d want=%d", count, want)
	}
}

func newBuiltinPolicyTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	migration, err := assetlibrary.MigrationFiles.ReadFile("migrations/006_builtin_mcp_policy.sql")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := pool.Exec(t.Context(), string(migration)); err != nil {
			t.Fatal(err)
		}
	}
	return pool
}
