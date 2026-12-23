package personalmemorytest

import (
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/records"
	memory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"
	"github.com/jackc/pgx/v5/pgxpool"
)

// NativeService 保留真实 PG 业务事务并注入内存版统一分层记忆 Store 供单元测试验证。
func NativeService(t *testing.T) (memory.Service, *memory.StoreRepository, *memory.StoreEngine, store.Store, *records.Store) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	recStore, err := records.New(t.Context(), pool)
	if err != nil {
		t.Fatal(err)
	}
	memStore := memstore.New()
	repo, err := memory.NewStoreRepository(memStore, recStore)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := memory.NewStoreEngine(memStore, recStore)
	if err != nil {
		t.Fatal(err)
	}
	service, err := memory.New(repo, memory.WithEngine(engine))
	if err != nil {
		t.Fatal(err)
	}
	return service, repo, engine, memStore, recStore
}
