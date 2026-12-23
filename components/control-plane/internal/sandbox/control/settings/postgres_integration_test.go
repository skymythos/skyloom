package sandboxsettings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestPostgresRepositoryMigrationAndConcurrentCAS(t *testing.T) {
	dsn := pgtest.Isolated(t)
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := fmt.Sprintf("sandboxsettings_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(context.Background(), `DROP SCHEMA `+schema+` CASCADE`) })

	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repository := NewPostgresRepository(pool)
	if err := repository.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := repository.Migrate(ctx); err != nil {
		t.Fatalf("idempotent Migrate() = %v", err)
	}
	initial := DefaultCatalog("registry.example/fusion-runner:v1", "registry.example/development:v1")
	// timestamptz 的精度是微秒，纳秒部分会在写入时被截断。这里刻意造一个带纳秒
	// 余数的时间戳，并按截断后的值断言：既固定了往返精度契约，也不依赖宿主机
	// 时钟粒度（macOS 的 time.Now() 只有微秒粒度，Linux 有纳秒粒度，直接用
	// time.Now() 会让同一份断言在本地恒过、在 CI 恒挂）。
	updatedAt := time.Now().UTC().Truncate(time.Microsecond).Add(45 * time.Nanosecond)
	persistedUpdatedAt := updatedAt.Truncate(time.Microsecond)
	initial.UpdatedBy, initial.UpdatedAt = "test", updatedAt
	created, err := repository.Save(ctx, initial, 0)
	if err != nil || created.Revision != 1 {
		t.Fatalf("Save(create) = %#v, %v", created, err)
	}
	if created.UpdatedBy != initial.UpdatedBy || !created.UpdatedAt.Equal(persistedUpdatedAt) {
		t.Fatalf("Save(create) metadata = %#v, want updatedBy=%q updatedAt=%s", created, initial.UpdatedBy, persistedUpdatedAt)
	}
	assertPersistedConfigurationContainsSpecOnly(t, ctx, admin, schema)

	got, err := repository.Get(ctx)
	if err != nil {
		t.Fatalf("Get() = %v", err)
	}
	if got.Revision != created.Revision || got.UpdatedBy != created.UpdatedBy || !got.UpdatedAt.Equal(created.UpdatedAt) {
		t.Fatalf("Get() metadata = %#v, want %#v", got, created)
	}

	var wait sync.WaitGroup
	errorsOut := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wait.Add(1)
		go func() { defer wait.Done(); _, err := repository.Save(ctx, initial, created.Revision); errorsOut <- err }()
	}
	wait.Wait()
	close(errorsOut)
	succeeded, conflicted := 0, 0
	for err := range errorsOut {
		if err == nil {
			succeeded++
		} else if errors.Is(err, ErrRevisionConflict) {
			conflicted++
		} else {
			t.Fatal(err)
		}
	}
	if succeeded != 1 || conflicted != 1 {
		t.Fatalf("CAS outcomes succeeded=%d conflicted=%d", succeeded, conflicted)
	}
	got, err = repository.Get(ctx)
	if err != nil {
		t.Fatalf("Get() after CAS = %v", err)
	}
	if got.Revision != 2 {
		t.Fatalf("Get() after CAS revision = %d, want 2", got.Revision)
	}
	assertPersistedConfigurationContainsSpecOnly(t, ctx, admin, schema)
	if _, err := pool.Exec(ctx, `UPDATE sandbox_runtime_catalog SET configuration = configuration || '{"revision": 99}'::jsonb WHERE id=1`); err == nil {
		t.Fatal("database accepted shadow revision in configuration JSON")
	}

	service, err := New(ctx, repository, DefaultBootstrapCatalog("registry.example/fusion-runner:v1", "registry.example/development:v1"))
	if err != nil {
		t.Fatalf("New(bootstrap) on existing catalog = %v", err)
	}
	migrated, err := service.ResolveCatalog(ctx)
	if err != nil {
		t.Fatalf("ResolveCatalog() after companion seed = %v", err)
	}
	if !migrated.CompanionTierSeeded || !hasCompanionResource(migrated.Development.Sizes) || migrated.Revision != 3 {
		t.Fatalf("postgres companion seed = %+v", migrated)
	}
	assertPersistedConfigurationContainsSpecOnly(t, ctx, admin, schema)
}

func assertPersistedConfigurationContainsSpecOnly(t *testing.T, ctx context.Context, pool *pgxpool.Pool, schema string) {
	t.Helper()
	var raw []byte
	if err := pool.QueryRow(ctx, `SELECT configuration FROM `+schema+`.sandbox_runtime_catalog WHERE id=1`).Scan(&raw); err != nil {
		t.Fatalf("read persisted configuration = %v", err)
	}
	var configuration map[string]json.RawMessage
	if err := json.Unmarshal(raw, &configuration); err != nil {
		t.Fatalf("decode persisted configuration = %v", err)
	}
	for _, field := range []string{"revision", "updatedBy", "updatedAt"} {
		if _, found := configuration[field]; found {
			t.Errorf("persisted configuration must not contain %q: %s", field, raw)
		}
	}
}
