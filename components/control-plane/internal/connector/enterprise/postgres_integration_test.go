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

func TestPostgresOAuthConsumptionAndCredentialRotation(t *testing.T) {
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
	// timestamptz 精度为微秒，先截断再派生所有时间戳，避免下面的 ExpiresAt 精确
	// 比较在纳秒粒度时钟（Linux/CI）上因写入截断而失败。
	now := time.Now().UTC().Truncate(time.Microsecond)
	suffix := now.Format("150405.000000000")
	txID, connectionID := "oauth-integration-"+suffix, "connection-integration-"+suffix
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM enterprise_connector.oauth_transactions WHERE id=$1`, txID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM enterprise_connector.content_connections WHERE id=$1`, connectionID)
	})
	state := sha256.Sum256([]byte(txID))
	transaction := enterpriseconnector.AuthorizationTransaction{ID: txID, Purpose: enterpriseconnector.PurposeLogin, Provider: "lark", StateHash: state[:], Verifier: enterpriseconnector.TokenEnvelope{KeyVersion: "test-v1", Ciphertext: "encrypted"}, Nonce: "nonce", ReturnTo: "/w/test", RedirectURI: "https://old.example/auth/enterprise/lark/callback", CreatedAt: now, ExpiresAt: now.Add(time.Minute)}
	if err = repository.CreateAuthorization(t.Context(), transaction); err != nil {
		t.Fatal(err)
	}
	consumed, err := repository.ConsumeAuthorization(t.Context(), state[:], now)
	if err != nil || consumed.RedirectURI != transaction.RedirectURI {
		t.Fatalf("redirect URI = %q, err=%v", consumed.RedirectURI, err)
	}
	if _, err = repository.ConsumeAuthorization(t.Context(), state[:], now); !errors.Is(err, enterpriseconnector.ErrAuthorizationExpired) {
		t.Fatalf("second consumption must require a new authorization: %v", err)
	}

	expires := now.Add(time.Minute)
	connection := enterpriseconnector.ContentConnection{ID: connectionID, Provider: "lark", WorkspaceID: "workspace-integration", OwnerUserID: "user-integration", ExternalTenantID: "tenant", AppID: "app-a", ExternalSubject: "ou_user", GrantedScopes: []string{"docs:read"}, Status: enterpriseconnector.ConnectionActive, ExpiresAt: &expires, CreatedAt: now, UpdatedAt: now}
	credential := enterpriseconnector.ConnectionCredential{ConnectionID: connectionID, Token: enterpriseconnector.TokenEnvelope{KeyVersion: "test-v1", Ciphertext: "encrypted-token"}, ExpiresAt: &expires}
	if err = repository.SaveConnection(t.Context(), connection, credential); err != nil {
		t.Fatal(err)
	}
	rotatedExpiry := now.Add(2 * time.Hour)
	rotated := enterpriseconnector.ConnectionCredential{ConnectionID: connectionID, Token: enterpriseconnector.TokenEnvelope{KeyVersion: "test-v2", Ciphertext: "rotated-encrypted-token"}, ExpiresAt: &rotatedExpiry}
	if err = repository.UpdateCredential(t.Context(), connectionID, rotated, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	storedConnection, storedCredential, err := repository.GetConnection(t.Context(), connectionID)
	if err != nil {
		t.Fatal(err)
	}
	if storedCredential.Token.Ciphertext != rotated.Token.Ciphertext || storedCredential.Token.KeyVersion != rotated.Token.KeyVersion || !storedConnection.ExpiresAt.Equal(rotatedExpiry) || storedConnection.AppID != "app-a" || storedConnection.ExternalSubject != "ou_user" {
		t.Fatalf("connection=%#v credential=%#v", storedConnection, storedCredential)
	}
	if err = repository.RevokeConnection(t.Context(), connectionID, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	storedConnection, storedCredential, err = repository.GetConnection(t.Context(), connectionID)
	if err != nil {
		t.Fatal(err)
	}
	if storedConnection.Status != enterpriseconnector.ConnectionRevoked || storedCredential.Token.Ciphertext != "" {
		t.Fatalf("revoked connection=%#v credential=%#v", storedConnection, storedCredential)
	}
}

func TestPostgresProviderConfigCASAndSecretRetention(t *testing.T) {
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
	id := "lark-integration-" + now.Format("150405000000000")
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM enterprise_connector.provider_configs WHERE id=$1`, id)
	})
	config := enterpriseconnector.ProviderConfig{OrganizationID: enterpriseconnector.DefaultOrganizationID, ID: id, Name: "Lark", Region: enterpriseconnector.ProviderRegionLark, AppID: "app", ExternalTenantID: "tenant-a", PublicBaseURL: "https://fusion.example", LoginEnabled: true, LarkCLIEnabled: true, UpdatedBy: "admin", UpdatedAt: now}
	secret := enterpriseconnector.TokenEnvelope{Ciphertext: "encrypted-secret", KeyVersion: "test-v1"}
	created, err := repository.SaveProviderConfig(t.Context(), enterpriseconnector.ProviderConfigRecord{Config: config}, &secret, 0)
	if err != nil {
		t.Fatal(err)
	}
	var legacyScopes []string
	if err = pool.QueryRow(t.Context(), `SELECT lark_cli_scopes FROM enterprise_connector.provider_configs WHERE organization_id=$1 AND id=$2`, enterpriseconnector.DefaultOrganizationID, id).Scan(&legacyScopes); err != nil || len(legacyScopes) != 0 {
		t.Fatalf("legacy scopes default = %v, err=%v", legacyScopes, err)
	}
	if _, err = pool.Exec(t.Context(), `UPDATE enterprise_connector.provider_configs SET lark_cli_scopes=ARRAY['legacy:scope'] WHERE organization_id=$1 AND id=$2`, enterpriseconnector.DefaultOrganizationID, id); err != nil {
		t.Fatal(err)
	}
	config.Name = "Lark updated"
	config.UpdatedAt = now.Add(time.Second)
	updated, err := repository.SaveProviderConfig(t.Context(), enterpriseconnector.ProviderConfigRecord{Config: config}, nil, created.Config.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Config.Revision != 2 || updated.Secret != secret || updated.SecretRevision != 1 || !updated.Config.LarkCLIEnabled {
		t.Fatalf("updated = %#v", updated)
	}
	if err = pool.QueryRow(t.Context(), `SELECT lark_cli_scopes FROM enterprise_connector.provider_configs WHERE organization_id=$1 AND id=$2`, enterpriseconnector.DefaultOrganizationID, id).Scan(&legacyScopes); err != nil || len(legacyScopes) != 1 || legacyScopes[0] != "legacy:scope" {
		t.Fatalf("legacy scopes after update = %v, err=%v", legacyScopes, err)
	}
	if _, err = repository.SaveProviderConfig(t.Context(), enterpriseconnector.ProviderConfigRecord{Config: config}, nil, created.Config.Revision); !errors.Is(err, enterpriseconnector.ErrRevisionConflict) {
		t.Fatalf("stale save error = %v", err)
	}
	// message_enabled round-trips and the partial unique index allows one
	// message channel per organization; the violation surfaces as a CAS
	// conflict rather than a raw database error.
	config.MessageEnabled = true
	messaging, err := repository.SaveProviderConfig(t.Context(), enterpriseconnector.ProviderConfigRecord{Config: config}, nil, updated.Config.Revision)
	if err != nil || !messaging.Config.MessageEnabled || messaging.Config.Revision != 3 {
		t.Fatalf("message enabled save = %#v err=%v", messaging, err)
	}
	if loaded, getErr := repository.GetProviderConfig(t.Context(), enterpriseconnector.DefaultOrganizationID, id); getErr != nil || !loaded.Config.MessageEnabled {
		t.Fatalf("loaded = %#v err=%v", loaded, getErr)
	}
	otherID := id + "-second"
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM enterprise_connector.provider_configs WHERE id=$1`, otherID)
	})
	other := config
	other.ID = otherID
	if _, err = repository.SaveProviderConfig(t.Context(), enterpriseconnector.ProviderConfigRecord{Config: other}, &secret, 0); !errors.Is(err, enterpriseconnector.ErrRevisionConflict) {
		t.Fatalf("second message channel error = %v", err)
	}
	other.MessageEnabled = false
	if _, err = repository.SaveProviderConfig(t.Context(), enterpriseconnector.ProviderConfigRecord{Config: other}, &secret, 0); err != nil {
		t.Fatalf("second provider without message channel: %v", err)
	}
}
