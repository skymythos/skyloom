package diagnosticexecution_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	diagnosticexecution "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnosticexecution"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func postgresFixture(t *testing.T) (*diagnosticexecution.PostgresRepository, string) {
	t.Helper()
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository, err := diagnosticexecution.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return repository, dsn
}

func TestPostgresDurableAcceptRestartAndLeases(t *testing.T) {
	repository, dsn := postgresFixture(t)
	service, bodies, request := fixtureService(repository)
	now := time.Now().UTC()
	service.Now = func() time.Time { return now }
	accepted := fixtureArtifact(t, request, "accepted")
	if _, err := service.Accept(t.Context(), request, accepted); err != nil {
		t.Fatal(err)
	}
	terminal := fixtureArtifact(t, request, "terminal")
	if _, err := service.Accept(t.Context(), request, terminal); err != nil {
		t.Fatal(err)
	}
	// 新连接池模拟控制面进程重建，不依赖旧实例内存结果。
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	restarted, _ := diagnosticexecution.NewPostgresRepository(pool)
	service.Repository = restarted
	listed, err := service.List(t.Context(), diagnosticexecution.ScopeOf(request), terminal.ExecutionID, 10)
	if err != nil || len(listed) != 2 {
		t.Fatalf("restart list: %#v %v", listed, err)
	}
	if _, err = service.Accept(t.Context(), request, accepted); err != nil {
		t.Fatal(err)
	}
	receipt, raw, err := service.Read(t.Context(), diagnosticexecution.ScopeOf(request), terminal.ExecutionID, "terminal")
	if err != nil || string(raw) != string(terminal.Body) || !receipt.Ready {
		t.Fatalf("restart read: %v", err)
	}
	first, err := service.ClaimPending(t.Context(), "old", time.Second, 10)
	if err != nil || len(first) != 1 {
		t.Fatalf("claim: %#v %v", first, err)
	}
	now = now.Add(2 * time.Second)
	second, err := service.ClaimPending(t.Context(), "new", time.Minute, 10)
	if err != nil || len(second) != 1 {
		t.Fatalf("recover lease: %#v %v", second, err)
	}
	if err = service.CompleteLearning(t.Context(), first[0].ID, first[0].LeaseToken, "completed"); !errors.Is(err, diagnosticexecution.ErrLeaseLost) {
		t.Fatalf("stale lease: %v", err)
	}
	if err = service.CompleteLearning(t.Context(), second[0].ID, second[0].LeaseToken, "completed"); err != nil {
		t.Fatal(err)
	}
	if err = service.Revoke(t.Context(), diagnosticexecution.ScopeOf(request)); err != nil {
		t.Fatal(err)
	}
	if _, _, err = service.Read(t.Context(), diagnosticexecution.ScopeOf(request), terminal.ExecutionID, "terminal"); !errors.Is(err, diagnosticexecution.ErrDenied) {
		t.Fatalf("revoked read: %v", err)
	}
	if err = service.PurgeExpired(t.Context(), 10); err != nil {
		t.Fatal(err)
	}
	if len(bodies.values) != 0 {
		t.Fatal("revoked bodies retained")
	}
}

func TestPostgresConcurrentDigestConflictAndNoBodyInMetadata(t *testing.T) {
	repository, _ := postgresFixture(t)
	service, bodies, request := fixtureService(repository)
	artifact := fixtureArtifact(t, request, "accepted")
	conflict := artifact
	conflict.Body = append([]byte(" "), artifact.Body...)
	conflict.Digest = diagnosticexecution.DigestBytes(conflict.Body)
	var group sync.WaitGroup
	results := make(chan error, 2)
	for _, input := range []struct{ body bool }{{false}, {true}} {
		group.Add(1)
		go func(other bool) {
			defer group.Done()
			value := artifact
			if other {
				value = conflict
			}
			_, err := service.Accept(context.Background(), request, value)
			results <- err
		}(input.body)
	}
	group.Wait()
	close(results)
	successes, conflicts := 0, 0
	for err := range results {
		if err == nil {
			successes++
		} else if errors.Is(err, diagnosticexecution.ErrConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if successes != 1 || conflicts != 1 || len(bodies.values) != 1 {
		t.Fatalf("concurrent receive: %d/%d objects=%d", successes, conflicts, len(bodies.values))
	}
	var columns int
	err := diagnosticexecution.PoolForTest(repository).QueryRow(t.Context(), `SELECT count(*) FROM information_schema.columns WHERE table_name='sandbox_diagnostic_receipts' AND column_name IN ('body','code','source_code','compiled_code','input','output','trace')`).Scan(&columns)
	if err != nil || columns != 0 {
		t.Fatalf("body fields in metadata: %d %v", columns, err)
	}
}
