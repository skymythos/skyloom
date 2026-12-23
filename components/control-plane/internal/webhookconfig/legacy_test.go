package webhookconfig

import (
	"errors"
	"sync"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func publicAddressRepository(t *testing.T) *PostgresRepository {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return NewPostgresRepository(pool)
}

func TestUpgradePreservesWebhookAndImportsConsoleOnlyOnce(t *testing.T) {
	r := publicAddressRepository(t)
	_, err := r.pool.Exec(t.Context(), `CREATE TABLE platform_webhook_config (
		singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
		public_base_url text NOT NULL, revision bigint NOT NULL CHECK(revision>0));
		INSERT INTO platform_webhook_config VALUES(true,'https://hooks.example',5)`)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertSettings(t, r, "https://hooks.example", "", 5)
	if err := r.ImportConsolePublicBaseURL(t.Context(), " https://console.example/ "); err != nil {
		t.Fatal(err)
	}
	assertSettings(t, r, "https://hooks.example", "https://console.example", 6)
	if _, err := r.Save(t.Context(), "https://other-hooks.example", "", 6); err != nil {
		t.Fatal(err)
	}
	if err := r.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	// 旧环境变量即使已失效也不能覆盖管理员明确清空的值或阻止下次启动。
	if err := r.ImportConsolePublicBaseURL(t.Context(), "https://obsolete.example/path"); err != nil {
		t.Fatal(err)
	}
	assertSettings(t, r, "https://other-hooks.example", "", 7)
}

func TestConsoleImportFreshInitializationAndConcurrentStartup(t *testing.T) {
	r := publicAddressRepository(t)
	if err := r.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := r.ImportConsolePublicBaseURL(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	assertSettings(t, r, "", "", 0)
	var wg sync.WaitGroup
	failures := make(chan error, 2)
	for range 2 {
		wg.Go(func() { failures <- r.ImportConsolePublicBaseURL(t.Context(), "https://console.example") })
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		if err != nil {
			t.Fatal(err)
		}
	}
	assertSettings(t, r, "", "https://console.example", 1)
	if err := r.ImportConsolePublicBaseURL(t.Context(), "https://ignored.example"); err != nil {
		t.Fatal(err)
	}
	assertSettings(t, r, "", "https://console.example", 1)
}

func TestConsoleImportRejectsInvalidAndReportsStorageFailures(t *testing.T) {
	var missing *PostgresRepository
	if err := missing.ImportConsolePublicBaseURL(t.Context(), ""); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	r := publicAddressRepository(t)
	if err := r.ImportConsolePublicBaseURL(t.Context(), "https://console.example"); err == nil {
		t.Fatal("missing table reported successful import")
	}
	if err := r.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := r.ImportConsolePublicBaseURL(t.Context(), "https://console.example/path"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	assertSettings(t, r, "", "", 0)
}
