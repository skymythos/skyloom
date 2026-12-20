package llmgateway

import (
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func gatewayArchiveUserRepository(t *testing.T, backend string) (Repository, string) {
	t.Helper()
	if backend == "file" {
		return fileRegistry(t).repository, "user-1"
	}
	pool, identities, err := identity.OpenPostgres(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository := NewPostgresRepository(pool)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	user, err := identity.NewService(identities).Bootstrap(t.Context(), identity.BootstrapInput{Email: "archive@example.com", DisplayName: "Archive", Password: "correct horse battery staple", OrganizationName: "Archive", OrganizationSlug: "archive"})
	if err != nil {
		t.Fatal(err)
	}
	return repository, user.ID
}

func TestGatewayArchiveRevokesUserKeyWithoutDeletingHistory(t *testing.T) {
	for _, backend := range []string{"file", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			repository, userID := gatewayArchiveUserRepository(t, backend)
			gateway, err := normalizeGateway(testGateway())
			if err != nil {
				t.Fatal(err)
			}
			gateway.Models = map[string]Model{}
			gateway, err = repository.SaveGateway(t.Context(), gateway, 0)
			if err != nil {
				t.Fatal(err)
			}
			key := encryptedCredential{UserID: userID, GatewayID: gateway.ID, Ciphertext: "history", WrappedDEK: "wrapped", KeyVersion: "v1", Configured: true, Revision: 1, UpdatedAt: time.Now()}
			if _, err = repository.SaveCredential(t.Context(), key, 0); err != nil {
				t.Fatal(err)
			}
			if err = repository.DeleteGateway(t.Context(), gateway.ID, gateway.Revision); err != nil {
				t.Fatal(err)
			}
			latest, err := repository.GetCredential(t.Context(), userID, gateway.ID)
			if err != nil || latest.Configured || latest.Revision != 2 {
				t.Fatalf("user key not revoked: %+v, %v", latest, err)
			}
			switch stored := repository.(type) {
			case *FileRepository:
				if old := stored.credentials[credentialRevisionKey(userID, gateway.ID, 1)]; !old.Configured || old.Ciphertext != "history" {
					t.Fatal("user history lost")
				}
			case *PostgresRepository:
				var retained bool
				if err = stored.pool.QueryRow(t.Context(), "SELECT EXISTS(SELECT 1 FROM user_llm_credential_revisions WHERE gateway_id=$1 AND revision=1 AND configured AND ciphertext='history')", gateway.ID).Scan(&retained); err != nil || !retained {
					t.Fatalf("user history lost: %v", err)
				}
			}
			key.Revision = 3
			if _, err = repository.SaveCredential(t.Context(), key, 2); err == nil {
				t.Fatal("deleted gateway user key reactivated")
			}
		})
	}
}
