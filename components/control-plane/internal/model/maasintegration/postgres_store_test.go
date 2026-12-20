package maasintegration

import (
	"context"
	"errors"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func postgresFixture(t *testing.T) fixture {
	t.Helper()
	f := newFixture(t)
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	persistence := NewPostgresStore(pool)
	if err = persistence.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	users := identity.NewPostgresRepository(pool)
	if err = users.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, principal := range []identity.Principal{f.admin, {SubjectID: f.member.ID, Email: f.member.Email, DisplayName: f.member.DisplayName}} {
		if err = users.CreateUser(t.Context(), identity.User{ID: principal.SubjectID, Email: principal.Email, DisplayName: principal.DisplayName, Status: identity.UserActive, Revision: 1}); err != nil {
			t.Fatal(err)
		}
	}
	repository := gateway.NewPostgresRepository(pool)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	keys, err := gateway.NewAESKeyProvider("test-v1", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	registry := gateway.NewService(repository, keys)
	if err = registry.SetCredentialAuthority(f.service.identities); err != nil {
		t.Fatal(err)
	}
	f.service, err = NewService(f.service.config, persistence, f.users, f.service.identities, registry)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// 实际 PG 保存选择、密文和回执，重建服务后依然只认领原来的个人/项目 Key。
func TestPostgresRestartPreservesSelectionAndCredentialRevisions(t *testing.T) {
	f := postgresFixture(t)
	f.selectAndReconcile(t)
	persistence := f.service.store.(*PostgresStore)
	if err := persistence.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	restarted, err := NewService(f.service.config, persistence, f.users, f.service.identities, f.service.gateways)
	if err != nil {
		t.Fatal(err)
	}
	if err = restarted.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	state, err := restarted.Platform(f.adminCtx)
	if err != nil || !state.Selected || !state.Ready || state.Revision != 1 {
		t.Fatalf("state=%+v %v", state, err)
	}
	account, err := restarted.Account(f.memberCtx)
	if err != nil || account.State != "ready" {
		t.Fatalf("account=%+v %v", account, err)
	}
	statuses, err := restarted.gateways.StatusCurrent(f.memberCtx, GatewayID)
	if err != nil || statuses[0].Revision != 1 {
		t.Fatalf("revision changed: %v", err)
	}
	if _, err = persistence.Select(t.Context(), f.service.config.binding(), 0); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}

// 另一个副本持有账号锁时不阻塞 HTTP；锁使用独立连接，单连接业务池也不会自锁。
func TestPostgresDistributedAccountLockAndCancellation(t *testing.T) {
	f := postgresFixture(t)
	store := f.service.store.(*PostgresStore)
	entered, release := make(chan struct{}), make(chan struct{})
	result := make(chan error, 1)
	go func() {
		result <- store.WithLock(t.Context(), "same-user", func(context.Context) error { close(entered); <-release; return nil })
	}()
	<-entered
	if err := store.WithLock(t.Context(), "same-user", func(context.Context) error { t.Error("two replicas acquired same account"); return nil }); !errors.Is(err, errBusy) {
		t.Fatal(err)
	}
	close(release)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := store.WithLock(ctx, "same-user", func(context.Context) error { return nil }); err == nil {
		t.Fatal("cancelled lock acquired")
	}
}

// 远端 generation 是不透明的 64 位整数，历史 int4 列升级后可恢复原回执交付。
func TestPostgresLargeCredentialGenerationAndUpgrade(t *testing.T) {
	f := postgresFixture(t)
	store := f.service.store.(*PostgresStore)
	if _, err := store.pool.Exec(t.Context(), `ALTER TABLE maas_integration_accounts ALTER COLUMN generation TYPE integer`); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.remote.keys[f.member.ID] = credential{KeyID: "large-generation", APIKey: "member-large-generation", Generation: 369664754532352}
	f.selectAndReconcile(t)
	stored, err := store.LoadAccount(t.Context(), f.member.ID)
	if err != nil || stored.Generation != 369664754532352 || stored.State != "ready" {
		t.Fatalf("large generation receipt=%+v %v", stored, err)
	}
}
func TestPostgresManualCredentialConflictRemainsDurable(t *testing.T) {
	f := postgresFixture(t)
	f.selectAndReconcile(t)
	if _, err := f.service.gateways.SetCurrent(f.memberCtx, gateway.SetCredentialRequest{GatewayID: GatewayID, APIKey: "manual", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	if err := f.service.Reconcile(t.Context()); !errors.Is(err, gateway.ErrRevisionConflict) {
		t.Fatal(err)
	}
	stored, err := f.service.store.LoadAccount(t.Context(), f.member.ID)
	if err != nil || stored.State != "conflict" || stored.UpdatedAt.Before(time.Now().Add(-time.Minute)) {
		t.Fatalf("receipt=%+v %v", stored, err)
	}
}
