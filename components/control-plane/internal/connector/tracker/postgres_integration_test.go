package trackerconnector_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"testing"
	"time"

	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresTrackerDefinitions(t *testing.T) {
	_, repository, _ := newTrackerPostgres(t)
	ctx := t.Context()
	registry := trackerconnector.NewService(repository, newTestKeys(t))
	for range 2 {
		if err := registry.BootstrapDefaults(ctx); err != nil {
			t.Fatal(err)
		}
	}
	linear, err := repository.GetConnector(ctx, "linear")
	if err != nil || linear.Name != "Linear" || linear.BaseURL != "https://linear.app" || linear.APIBaseURL != "https://api.linear.app/graphql" || linear.Enabled || linear.Revision != 1 {
		t.Fatalf("seed = %#v, %v", linear, err)
	}
	if _, err = registry.Save(adminContext(), trackerconnector.SaveRequest{Connector: trackerconnector.Connector{ID: "linear", Name: "Company Linear", Provider: trackerconnector.ProviderLinear, BaseURL: "https://linear.example", Enabled: false}, ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	if err = registry.BootstrapDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	linear, err = repository.GetConnector(ctx, "linear")
	if err != nil || linear.Name != "Company Linear" || linear.Enabled || linear.Revision != 2 {
		t.Fatalf("admin definition was overwritten: %#v, %v", linear, err)
	}
	if _, err = repository.SaveConnector(ctx, linear, 1); !errors.Is(err, trackerconnector.ErrRevisionConflict) {
		t.Fatalf("stale SaveConnector error = %v", err)
	}
}

func TestPostgresTrackerCredentialLifecycle(t *testing.T) {
	_, repository, userID := newTrackerPostgres(t)
	ctx := t.Context()
	registry := trackerconnector.NewService(repository, newTestKeys(t))
	bootstrapLinear(t, registry)
	member := userContext(userID)
	status, err := registry.SetCurrent(member, trackerconnector.SetCredentialRequest{ConnectorID: "linear", Token: "lin_api_key"})
	if err != nil || !status.Configured || status.Revision != 1 {
		t.Fatalf("SetCurrent() = %#v, %v", status, err)
	}
	stored, err := repository.GetCredential(ctx, userID, "linear", 0)
	if err != nil || !stored.Configured || stored.Revision != 1 || stored.Ciphertext == "" || stored.WrappedDEK == "" || stored.KeyVersion != "test-v1" {
		t.Fatalf("stored credential = %#v, %v", stored, err)
	}
	rotated, err := registry.SetCurrent(member, trackerconnector.SetCredentialRequest{ConnectorID: "linear", Token: "rotated_key", ExpectedRevision: 1})
	if err != nil || rotated.Revision != 2 {
		t.Fatalf("rotate = %#v, %v", rotated, err)
	}
	current, err := repository.GetCredential(ctx, userID, "linear", 0)
	if err != nil || current.Revision != 2 || current.Ciphertext == stored.Ciphertext {
		t.Fatalf("rotated credential = %#v, %v", current, err)
	}
	history, err := repository.GetCredential(ctx, userID, "linear", 1)
	if err != nil || history.Revision != 1 || history.Ciphertext != stored.Ciphertext {
		t.Fatalf("history = %#v, %v", history, err)
	}
	deleted, err := registry.DeleteCurrent(member, trackerconnector.DeleteCredentialRequest{ConnectorID: "linear", ExpectedRevision: 2})
	if err != nil || deleted.Configured || deleted.Revision != 3 {
		t.Fatalf("DeleteCurrent() = %#v, %v", deleted, err)
	}
	if _, err = repository.GetCredential(ctx, userID, "linear", 0); !errors.Is(err, trackerconnector.ErrNotFound) {
		t.Fatalf("revoked credential error = %v", err)
	}
}

func TestPostgresTrackerCredentialCAS(t *testing.T) {
	_, repository, userID := newTrackerPostgres(t)
	ctx := t.Context()
	registry := trackerconnector.NewService(repository, newTestKeys(t))
	bootstrapLinear(t, registry)
	if _, err := registry.SetCurrent(userContext(userID), trackerconnector.SetCredentialRequest{ConnectorID: "linear", Token: "lin_api_key"}); err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	var wait sync.WaitGroup
	for _, ciphertext := range []string{"cipher-a", "cipher-b"} {
		wait.Add(1)
		go func(ciphertext string) {
			defer wait.Done()
			_, err := repository.SaveCredential(ctx, trackerconnector.EncryptedCredential{UserID: userID, ConnectorID: "linear", Ciphertext: ciphertext, WrappedDEK: "wrapped", KeyVersion: "test-v1", Configured: true, UpdatedAt: time.Now().UTC()}, 1)
			results <- err
		}(ciphertext)
	}
	wait.Wait()
	close(results)
	succeeded, conflicted := 0, 0
	for result := range results {
		switch {
		case result == nil:
			succeeded++
		case errors.Is(result, trackerconnector.ErrRevisionConflict):
			conflicted++
		default:
			t.Fatalf("SaveCredential() error = %v", result)
		}
	}
	if succeeded != 1 || conflicted != 1 {
		t.Fatalf("CAS outcomes succeeded=%d conflicted=%d", succeeded, conflicted)
	}
	if _, err := repository.SaveCredential(ctx, trackerconnector.EncryptedCredential{UserID: userID, ConnectorID: "linear", Ciphertext: "stale", WrappedDEK: "wrapped", KeyVersion: "test-v1", Configured: true}, 1); !errors.Is(err, trackerconnector.ErrRevisionConflict) {
		t.Fatalf("stale CAS error = %v", err)
	}
}

func newTrackerPostgres(t *testing.T) (*pgxpool.Pool, *trackerconnector.PostgresRepository, string) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	repository := trackerconnector.NewPostgresRepository(pool)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatalf("second Migrate() error = %v", err)
	}
	userID := randomTrackerUUID(t)
	if _, err = pool.Exec(t.Context(), `INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,'Tracker Test','active','unused',now(),now())`, userID, userID[:8]+"@example.test"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM tracker_connectors WHERE id=$1`, "linear")
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id=$1`, userID)
	})
	return pool, repository, userID
}

func randomTrackerUUID(t *testing.T) string {
	t.Helper()
	value := make([]byte, 16)
	if _, err := rand.Read(value); err != nil {
		t.Fatal(err)
	}
	value[6] = value[6]&0x0f | 0x40
	value[8] = value[8]&0x3f | 0x80
	encoded := hex.EncodeToString(value)
	return encoded[:8] + "-" + encoded[8:12] + "-" + encoded[12:16] + "-" + encoded[16:20] + "-" + encoded[20:]
}
