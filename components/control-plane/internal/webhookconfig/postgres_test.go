package webhookconfig

import (
	"errors"
	"math"
	"sync"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestCanonicalURL(t *testing.T) {
	for _, input := range []string{"", "  ", "https://hooks.example", " https://hooks.example/ ", "http://127.0.0.1:8081/"} {
		if _, err := canonicalURL(input); err != nil {
			t.Errorf("%q: %v", input, err)
		}
	}
	for _, input := range []string{"https://hooks.example/path", "https://user:secret@hooks.example", "https://hooks.example?x=1", "https://hooks.example?", "https://hooks.example#", "https://hooks.example#hash", "ftp://hooks.example", "//hooks.example", "https://:8081", "https://hooks.example/%2f", "https://hooks.example//"} {
		if _, err := canonicalURL(input); !errors.Is(err, ErrInvalid) {
			t.Errorf("accepted %q: %v", input, err)
		}
	}
	if got, _ := canonicalURL(" https://hooks.example/ "); got != "https://hooks.example" {
		t.Fatal(got)
	}
}

func TestSettingsPersistenceAndConcurrentCAS(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	first, second := NewPostgresRepository(pool), NewPostgresRepository(pool)
	if err := first.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if initial, err := first.Get(t.Context()); err != nil || initial != (Config{}) {
		t.Fatalf("initial=%+v %v", initial, err)
	}
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, repo := range []*PostgresRepository{first, second} {
		wg.Go(func() {
			_, err := repo.Save(t.Context(), " https://hooks.example/ ", "https://console.example/", 0)
			results <- err
		})
	}
	wg.Wait()
	close(results)
	success, conflict := 0, 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, ErrConflict):
			conflict++
		default:
			t.Fatal(err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatalf("success=%d conflict=%d", success, conflict)
	}
	assertSettings(t, second, "https://hooks.example", "https://console.example", 1)
	if err := first.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertSettings(t, second, "https://hooks.example", "https://console.example", 1)
	if _, err := first.Save(t.Context(), "http://127.0.0.1:8081", "http://127.0.0.1:8080", 1); err != nil {
		t.Fatal(err)
	}
	assertSettings(t, second, "http://127.0.0.1:8081", "http://127.0.0.1:8080", 2)
	if _, err := second.Save(t.Context(), "https://changed.example", "https://invalid.example/path", 2); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid Console URL accepted: %v", err)
	}
	assertSettings(t, first, "http://127.0.0.1:8081", "http://127.0.0.1:8080", 2)
	if _, err := second.Save(t.Context(), "", "", 2); err != nil {
		t.Fatal(err)
	}
	assertSettings(t, first, "", "", 3)
	if _, err := second.Save(t.Context(), "https://stale.example", "https://stale-console.example", 2); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}

func assertSettings(t *testing.T, r *PostgresRepository, address, consoleAddress string, revision uint64) {
	t.Helper()
	got, err := r.Get(t.Context())
	if err != nil || got.PublicBaseURL != address || got.ConsolePublicBaseURL != consoleAddress || got.Revision != revision {
		t.Fatalf("settings=%+v err=%v", got, err)
	}
	if got, err := r.PublicBaseURL(t.Context()); err != nil || got != address {
		t.Fatalf("runtime=%q %v", got, err)
	}
	if got, err := r.ConsolePublicBaseURL(t.Context()); err != nil || got != consoleAddress {
		t.Fatalf("Console runtime=%q %v", got, err)
	}
}

func TestSettingsRejectInvalidAndUnavailable(t *testing.T) {
	var r *PostgresRepository
	if err := r.Migrate(t.Context()); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := r.Get(t.Context()); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := r.Save(t.Context(), "", "", 0); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := r.Save(t.Context(), "https://hooks.example/path", "", 0); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := r.Save(t.Context(), "", "", math.MaxInt64); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestSettingsStorageFailuresAreNotEmptyConfiguration(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	r := NewPostgresRepository(pool)
	// 表尚未迁移时是存储错误，不能当成尚未配置。
	if _, err := r.Get(t.Context()); err == nil {
		t.Fatal("missing table reported empty configuration")
	}
	if _, err := r.Save(t.Context(), "", "", 0); err == nil {
		t.Fatal("save reported success")
	}
	if _, err := r.Save(t.Context(), "", "", 1); err == nil {
		t.Fatal("update reported success")
	}
}
