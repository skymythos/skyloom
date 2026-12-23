package gitconnector_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/jackc/pgx/v5/pgxpool"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestPostgresRepositoryCredentialCASAndHistory(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	repository := gitconnector.NewPostgresRepository(pool)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	userID := randomUUID(t)
	suffix := userID[:8]
	connectorID := "git-test-" + suffix
	if _, err = pool.Exec(t.Context(), `INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,'Git Test','active','unused',now(),now())`, userID, suffix+"@example.test"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM git_connectors WHERE id=$1`, connectorID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id=$1`, userID)
	})
	connector, err := repository.SaveConnector(t.Context(), gitconnector.Connector{ID: connectorID, Name: "Test Git", Provider: gitconnector.ProviderGitLab, BaseURL: "https://" + suffix + ".example.test", APIBaseURL: "https://" + suffix + ".example.test/api/v4", Enabled: true}, 0)
	if err != nil || connector.Revision != 1 {
		t.Fatalf("SaveConnector() = %#v, %v", connector, err)
	}
	now := time.Now().UTC()
	results := make(chan error, 2)
	var wait sync.WaitGroup
	for _, ciphertext := range []string{"cipher-a", "cipher-b"} {
		wait.Add(1)
		go func(ciphertext string) {
			defer wait.Done()
			_, saveErr := repository.SaveCredential(context.Background(), gitconnector.EncryptedCredential{UserID: userID, ConnectorID: connectorID, Ciphertext: ciphertext, WrappedDEK: "wrapped", KeyVersion: "v1", Configured: true, UpdatedAt: now}, 0)
			results <- saveErr
		}(ciphertext)
	}
	wait.Wait()
	close(results)
	succeeded, conflicted := 0, 0
	for result := range results {
		if result == nil {
			succeeded++
		} else if errors.Is(result, gitconnector.ErrRevisionConflict) {
			conflicted++
		} else {
			t.Fatalf("SaveCredential() error = %v", result)
		}
	}
	if succeeded != 1 || conflicted != 1 {
		t.Fatalf("CAS outcomes succeeded=%d conflicted=%d", succeeded, conflicted)
	}
	current, err := repository.GetCredential(t.Context(), userID, connectorID, 0)
	if err != nil {
		t.Fatal(err)
	}
	rotated, err := repository.SaveCredential(t.Context(), gitconnector.EncryptedCredential{UserID: userID, ConnectorID: connectorID, Ciphertext: "cipher-2", WrappedDEK: "wrapped-2", KeyVersion: "v1", Configured: true, UpdatedAt: now.Add(time.Second)}, current.Revision)
	if err != nil || rotated.Revision != 2 {
		t.Fatalf("rotate = %#v, %v", rotated, err)
	}
	old, err := repository.GetCredential(t.Context(), userID, connectorID, 1)
	if err != nil || old.Revision != 1 {
		t.Fatalf("history = %#v, %v", old, err)
	}
	if _, err = repository.DeleteCredential(t.Context(), userID, connectorID, 2, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err = repository.GetCredential(t.Context(), userID, connectorID, 1); !errors.Is(err, gitconnector.ErrNotFound) {
		t.Fatalf("revoked history error = %v", err)
	}
}

func randomUUID(t *testing.T) string {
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
