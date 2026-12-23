package sandboxcatalog_test

import (
	"context"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxcatalogtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

type allocationWitnessFunc func(context.Context) ([]sandboxcatalog.ActiveAllocation, error)

func (f allocationWitnessFunc) ListActiveAllocations(ctx context.Context) ([]sandboxcatalog.ActiveAllocation, error) {
	return f(ctx)
}

func TestReservationRepairCannotReviveConcurrentRelease(t *testing.T) {
	repository := sandboxcatalogtest.NewMemoryRepository()
	service, err := sandboxcatalog.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	if err = service.RecordReservation(t.Context(), "cluster-a", "dev-a", 500, 512); err != nil {
		t.Fatal(err)
	}
	if err = service.ReleaseReservation(t.Context(), "cluster-a", "dev-a"); err != nil {
		t.Fatal(err)
	}
	if err = service.SetAllocationWitness(allocationWitnessFunc(func(ctx context.Context) ([]sandboxcatalog.ActiveAllocation, error) {
		if err := service.ReleaseReservation(ctx, "cluster-a", "dev-a"); err != nil {
			return nil, err
		}
		return []sandboxcatalog.ActiveAllocation{{ProviderInstanceID: "cluster-a", Identity: "dev-a", CPUMillis: 500, MemoryMiB: 512}}, nil
	})); err != nil {
		t.Fatal(err)
	}
	sandboxcatalog.AllocationFactsCPU(t.Context(), service)
	if err = service.SetAllocationWitness(staticWitness{}); err != nil {
		t.Fatal(err)
	}
	totals, known := sandboxcatalog.AllocationFactsCPU(t.Context(), service)
	if !known || totals["cluster-a"] != 0 {
		t.Fatalf("released capacity revived: known=%t cpu=%d", known, totals["cluster-a"])
	}
}

func TestReservationRepairCAS(t *testing.T) {
	t.Run("memory", func(t *testing.T) { checkReservationRepairCAS(t, sandboxcatalogtest.NewMemoryRepository()) })
	t.Run("postgres", func(t *testing.T) {
		pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool.Close)
		if err = identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
			t.Fatal(err)
		}
		repository := sandboxcatalog.NewPostgresRepository(pool)
		if err = repository.Migrate(t.Context()); err != nil {
			t.Fatal(err)
		}
		checkReservationRepairCAS(t, repository)
	})
}

func checkReservationRepairCAS(t *testing.T, repository sandboxcatalog.Repository) {
	t.Helper()
	value := sandboxcatalog.ResourceReservation{ProviderInstanceID: "cluster-a", Identity: "dev-a", CPUMillis: 500, MemoryMiB: 512, UpdatedAt: time.Now().UTC()}
	if applied, err := repository.CompareAndSwapReservation(t.Context(), value, 0); err != nil || !applied {
		t.Fatalf("initial repair: applied=%t err=%v", applied, err)
	}
	if applied, err := repository.CompareAndSwapReservation(t.Context(), value, 0); err != nil || applied {
		t.Fatalf("duplicate insertion: applied=%t err=%v", applied, err)
	}
	value.Released = true
	if err := repository.UpsertReservation(t.Context(), value); err != nil {
		t.Fatal(err)
	}
	value.Released = false
	// 同一时间戳与相同资源字段不能掩盖中间的释放，旧版本应失败。
	if applied, err := repository.CompareAndSwapReservation(t.Context(), value, 1); err != nil || applied {
		t.Fatalf("stale repair: applied=%t err=%v", applied, err)
	}
	if applied, err := repository.CompareAndSwapReservation(t.Context(), value, 2); err != nil || !applied {
		t.Fatalf("current repair: applied=%t err=%v", applied, err)
	}
	value.CPUMillis = -1
	if applied, err := repository.CompareAndSwapReservation(t.Context(), value, 3); err == nil || applied {
		t.Fatal("invalid quantities accepted")
	}
}
