package developmentenvironment

import (
	"context"
	"errors"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// 两个 Service 共享同一数据库而不共享 Go 锁；只有赢家允许分配资源。
func TestPostgresConcurrentPersonalEnvironmentCreation(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, _, err := identity.OpenPostgres(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repository := NewPostgresRepository(pool)
	if err := repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	userID := uuid.NewString()
	now := time.Now().UTC()
	if _, err := pool.Exec(t.Context(), "INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,'Bot Test','active','not-used',$3,$3)", userID, userID+"@example.test", now); err != nil {
		t.Fatal(err)
	}
	providers := []*personalFakeProvider{{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}, {status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}}
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, provider := range providers {
		service, err := New(Config{Provider: provider, EnvironmentRepository: repository, InstallationID: "fusion-test", Image: "registry.example/development@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"})
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			<-start
			_, err := service.Create(t.Context(), identity.Principal{SubjectID: userID}, CreateRequest{Name: "Bot Sandbox", Size: "standard", ActionID: "onboarding-11111111-1111-4111-8111-111111111111"})
			results <- err
		}()
	}
	close(start)
	successes := 0
	for range 2 {
		err := <-results
		if err == nil {
			successes++
		} else if !errors.Is(err, ErrLimit) {
			t.Fatal(err)
		}
	}
	if successes != 1 || providers[0].ensureCount+providers[1].ensureCount != 1 {
		t.Fatalf("successes=%d allocations=%d", successes, providers[0].ensureCount+providers[1].ensureCount)
	}
	// 单连接池也应能在锁内读写，不能重新借用同一池而死锁。
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.MaxConns = 1
	single, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer single.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	err = NewPostgresRepository(single).withPersonalCreation(ctx, userID, func(ctx context.Context) error {
		_, err := NewPostgresRepository(single).GetPersonalEnvironment(ctx, userID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	// 错误返回后锁必须释放；第二连接立即得到相同用户的锁。
	expected := errors.New("creation failed")
	if err := repository.withPersonalCreation(ctx, userID, func(ctx context.Context) error { return expected }); !errors.Is(err, expected) {
		t.Fatal(err)
	}
	if err := NewPostgresRepository(single).withPersonalCreation(ctx, userID, func(ctx context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	held := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan error, 1)
	go func() {
		finished <- repository.withPersonalCreation(t.Context(), userID, func(ctx context.Context) error { close(held); <-release; return nil })
	}()
	<-held
	waiting, stopWaiting := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer stopWaiting()
	invoked := false
	waitErr := NewPostgresRepository(single).withPersonalCreation(waiting, userID, func(ctx context.Context) error { invoked = true; return nil })
	close(release)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	if !errors.Is(waitErr, context.DeadlineExceeded) || invoked {
		t.Fatalf("canceled waiter invoked=%v err=%v", invoked, waitErr)
	}
	if err := repository.withPersonalCreation(t.Context(), userID, func(ctx context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}

}
