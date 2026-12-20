package enterpriseconnector_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestPostgresLoginChallengeCAS(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository, err := enterpriseconnector.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	id := "login-challenge-integration-" + now.Format("150405000000000")
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM enterprise_connector.login_challenges WHERE id=$1`, id)
	})
	nonceHash := sha256.Sum256([]byte("browser-proof"))
	stateHash := sha256.Sum256([]byte("oauth-state"))
	if err = repository.CreateLoginChallenge(t.Context(), enterpriseconnector.LoginChallengeRecord{ID: id, BrowserNonceHash: nonceHash[:], OAuthStateHash: stateHash[:], State: enterpriseconnector.LoginChallengePending, CreatedAt: now, ExpiresAt: now.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if _, err = repository.AuthorizeLoginChallenge(t.Context(), id, stateHash[:], enterpriseconnector.LoginChallengeOutcome{Token: enterpriseconnector.TokenEnvelope{KeyVersion: "test-v1", Ciphertext: "encrypted"}, ExpiresAt: now.Add(time.Hour), UserID: "u1"}, now); err != nil {
		t.Fatal(err)
	}
	if _, err = repository.CompleteLoginChallenge(t.Context(), id, nonceHash[:], now); err != nil {
		t.Fatal(err)
	}
	if _, err = repository.CompleteLoginChallenge(t.Context(), id, nonceHash[:], now); !errors.Is(err, enterpriseconnector.ErrAuthorization) {
		t.Fatalf("second completion error=%v", err)
	}
}
