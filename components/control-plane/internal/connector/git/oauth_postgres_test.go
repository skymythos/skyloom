package gitconnector_test

import (
	"context"
	"errors"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
	"sync"
	"testing"
	"time"
)

func TestPostgresOAuthAtomicMutationAndRevocation(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	repo := gitconnector.NewPostgresRepository(pool)
	if err = repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	user := randomUUID(t)
	if _, err = pool.Exec(t.Context(), `INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,'Test','active','unused',now(),now())`, user, user+"@example.test"); err != nil {
		t.Fatal(err)
	}
	connector, err := repo.SaveConnector(t.Context(), gitconnector.Connector{ID: "oauth-test", Name: "Test", Provider: gitconnector.ProviderGitLab, BaseURL: "https://git.example", APIBaseURL: "https://git.example/api/v4", Enabled: true}, 0)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	cfg, err := repo.SaveOAuthConfig(t.Context(), gitconnector.OAuthConfigRecord{ConnectorID: connector.ID, ClientID: "client", Ciphertext: "cipher", WrappedDEK: "wrapped", KeyVersion: "key", UpdatedAt: now}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repo.GetOAuthConfig(t.Context(), "missing"); !errors.Is(err, gitconnector.ErrNotFound) {
		t.Fatalf("missing config: %v", err)
	}
	if _, err = repo.SaveOAuthConfig(t.Context(), cfg, 0); !errors.Is(err, gitconnector.ErrRevisionConflict) {
		t.Fatalf("duplicate config: %v", err)
	}
	saved, err := repo.SaveOAuthConfig(t.Context(), cfg, 1)
	if err != nil || saved.Revision != 2 {
		t.Fatalf("config update: %#v %v", saved, err)
	}
	if _, err = repo.SaveOAuthConfig(t.Context(), cfg, 1); !errors.Is(err, gitconnector.ErrRevisionConflict) {
		t.Fatalf("stale config: %v", err)
	}
	cfg = saved
	tx := gitconnector.OAuthTransactionRecord{StateHash: "hash", ConnectorID: connector.ID, UserID: user, Ciphertext: "cipher", WrappedDEK: "wrapped", KeyVersion: "key", ReturnTo: "/", RedirectURI: "https://console/cb", ConnectorRevision: connector.Revision, ConfigRevision: cfg.Revision, ExpiresAt: now.Add(time.Minute)}
	if err = repo.SaveOAuthTransaction(t.Context(), tx); err != nil {
		t.Fatal(err)
	}
	if _, err = repo.TakeOAuthTransaction(t.Context(), "hash", randomUUID(t)); !errors.Is(err, gitconnector.ErrNotFound) {
		t.Fatalf("other user state: %v", err)
	}
	if _, err = repo.TakeOAuthTransaction(t.Context(), "hash", user); err != nil {
		t.Fatal(err)
	}
	if _, err = repo.TakeOAuthTransaction(t.Context(), "hash", user); !errors.Is(err, gitconnector.ErrNotFound) {
		t.Fatalf("state replay %v", err)
	}
	cred, err := repo.CompleteOAuthCredential(t.Context(), tx, gitconnector.EncryptedCredential{UserID: user, ConnectorID: connector.ID, Ciphertext: "cipher", WrappedDEK: "wrapped", KeyVersion: "key", Configured: true, AuthorizationType: "oauth", UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	tx.CredentialRevision = 1
	if _, err = repo.CompleteOAuthCredential(t.Context(), tx, gitconnector.EncryptedCredential{UserID: user, ConnectorID: connector.ID, Ciphertext: "new", WrappedDEK: "wrapped", KeyVersion: "key", Configured: true, AuthorizationType: "oauth", UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	tx.CredentialRevision = 0

	if _, err = repo.MutateOAuthCredential(t.Context(), connector, cfg.Revision+1, cred, func(v gitconnector.EncryptedCredential) (gitconnector.EncryptedCredential, error) { return v, nil }); !errors.Is(err, gitconnector.ErrRevisionConflict) {
		t.Fatalf("changed config mutation: %v", err)
	}
	stale := tx
	stale.ConnectorRevision++
	if _, err = repo.CompleteOAuthCredential(t.Context(), stale, cred); !errors.Is(err, gitconnector.ErrRevisionConflict) {
		t.Fatalf("changed connector: %v", err)
	}
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			_, e := repo.MutateOAuthCredential(context.Background(), connector, cfg.Revision, cred, func(v gitconnector.EncryptedCredential) (gitconnector.EncryptedCredential, error) {
				v.Ciphertext += "x"
				return v, nil
			})
			if e != nil {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	stored, err := repo.GetCredential(t.Context(), user, connector.ID, 1)
	if err != nil || stored.Ciphertext != "cipherxx" || stored.Revision != 1 {
		t.Fatalf("mutation %#v %v", stored, err)
	}
	if _, err = repo.DeleteCredential(t.Context(), user, connector.ID, 2, now); err != nil {
		t.Fatal(err)
	}
	if _, err = repo.MutateOAuthCredential(t.Context(), connector, cfg.Revision, cred, func(v gitconnector.EncryptedCredential) (gitconnector.EncryptedCredential, error) { return v, nil }); !errors.Is(err, gitconnector.ErrRevisionConflict) {
		t.Fatalf("revoked mutation %v", err)
	}
	if _, err = repo.SaveCredential(t.Context(), gitconnector.EncryptedCredential{UserID: user, ConnectorID: connector.ID, Ciphertext: "after-revoke", WrappedDEK: "wrapped", KeyVersion: "key", Configured: true, AuthorizationType: "oauth", UpdatedAt: now}, 3); err != nil {
		t.Fatal(err)
	}
	if _, err = repo.MutateOAuthCredential(t.Context(), connector, cfg.Revision, cred, func(v gitconnector.EncryptedCredential) (gitconnector.EncryptedCredential, error) { return v, nil }); !errors.Is(err, gitconnector.ErrRevisionConflict) {
		t.Fatalf("resurrected mutation %v", err)
	}
	if _, err = repo.CompleteOAuthCredential(t.Context(), tx, cred); !errors.Is(err, gitconnector.ErrRevisionConflict) {
		t.Fatalf("stale callback %v", err)
	}
}
