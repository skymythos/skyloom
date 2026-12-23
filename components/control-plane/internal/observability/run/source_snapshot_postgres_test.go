package observabilityrun_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresSourceSnapshotConcurrentReplayAndWholeRowProtection(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository, err := observabilityrun.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	service := observabilityrun.NewService(repository, time.Now)
	first := snapshotFixture()
	old, err := service.ApplySourceSnapshot(t.Context(), "owner", first)
	if err != nil {
		t.Fatal(err)
	}
	newer := first
	newer.Revision, newer.InputTokens, newer.Status = 2, 17, "succeeded"
	ended := newer.StartedAt.Add(time.Minute)
	newer.EndedAt = &ended
	var wg sync.WaitGroup
	results := make(chan error, 24)
	for range 8 {
		wg.Go(func() { _, e := service.ApplySourceSnapshot(t.Context(), "owner", first); results <- e })
		wg.Go(func() { _, e := service.ApplySourceSnapshot(t.Context(), "owner", newer); results <- e })
		wg.Go(func() { _, e := repository.Upsert(t.Context(), old); results <- e })
	}
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
	got, err := repository.Get(t.Context(), first.RunID)
	if err != nil || got.SourceRevision != 2 || got.InputTokens != 0 || got.Status != "completed" {
		t.Fatalf("concurrent projection lost: %+v err=%v", got, err)
	}
	if err = service.Purge(t.Context(), "ws", first.RunID, "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err = repository.Upsert(t.Context(), old); err != nil {
		t.Fatal(err)
	}
	if _, err = service.ApplySourceSnapshot(t.Context(), "other", newer); !errors.Is(err, observabilityrun.ErrSourceConflict) {
		t.Fatalf("foreign owner error=%v", err)
	}
	got, err = repository.Get(t.Context(), first.RunID)
	if err != nil || got.SourceRevision != 2 || got.PurgedAt == nil || got.Availability != observabilityrun.AvailabilityPurged {
		t.Fatalf("purge or revision lost: %+v err=%v", got, err)
	}
}
