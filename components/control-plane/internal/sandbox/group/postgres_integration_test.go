package group

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func postgresRepository(t *testing.T) (*PostgresRepository, *pgxpool.Pool) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repo := NewPostgresRepository(pool)
	for range 2 {
		if err = repo.Migrate(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	return repo, pool
}

func TestPostgresGroupLifecyclePersistsAndProtectsTombstone(t *testing.T) {
	repo, _ := postgresRepository(t)
	f := newFixture(t)
	f.s.cfg.Repository = repo
	access := f.acquire(t, "alice")
	var record Record
	err := repo.WithGroup(t.Context(), "group-a", func(session Session) error {
		var err error
		record, err = session.Load(t.Context())
		return err
	})
	if err != nil || record.Spec.OwnerID != "group-a" || record.Handle.ID != access.Handle.ID || len(record.Leases) != 1 {
		t.Fatalf("persisted=%+v err=%v", record, err)
	}
	f.auth.dissolved = true
	if err = f.s.Purge(t.Context(), "group-a"); err != nil {
		t.Fatal(err)
	}
	ids, err := repo.List(t.Context())
	if err != nil || len(ids) != 0 {
		t.Fatalf("active groups=%v err=%v", ids, err)
	}
	err = repo.WithGroup(t.Context(), "group-a", func(session Session) error {
		record.State = Running
		return session.Save(t.Context(), record)
	})
	if !errors.Is(err, ErrFenced) {
		t.Fatalf("resurrected group: %v", err)
	}
}

func TestPostgresGroupLockSerializesRepositoriesAndSurvivesCancellation(t *testing.T) {
	repo, pool := postgresRepository(t)
	other := NewPostgresRepository(pool)
	entered, release := make(chan struct{}), make(chan struct{})
	finished := make(chan error, 1)
	go func() {
		finished <- repo.WithGroup(t.Context(), "group-a", func(session Session) error {
			close(entered)
			<-release
			return session.Save(t.Context(), newFixtureRecord())
		})
	}()
	<-entered
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	err := other.WithGroup(ctx, "group-a", func(Session) error { t.Error("entered held group lock"); return nil })
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("held lock error=%v", err)
	}
	close(release)
	if err = <-finished; err != nil {
		t.Fatal(err)
	}
	ctx, cancel = context.WithCancel(t.Context())
	err = other.WithGroup(ctx, "group-a", func(Session) error { cancel(); return ctx.Err() })
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	ctx, cancel = context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err = repo.WithGroup(ctx, "group-a", func(session Session) error { _, err := session.Load(ctx); return err }); err != nil {
		t.Fatalf("canceled callback leaked lock: %v", err)
	}
}

func newFixtureRecord() Record {
	return Record{GroupChatID: "group-a", EnvironmentID: "group-env-a", Generation: 1, State: Provisioning}
}
