package customconnector_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/jackc/pgx/v5/pgxpool"

	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestPostgresOAuthConsumptionCredentialCASAndRevocationHistory(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	repository, _ := customconnector.NewPostgresRepository(pool)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	userID := customTestUUID(t)
	workspaceID := "custom-connector-" + userID[:8]
	if _, err = pool.Exec(t.Context(), `INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,'Custom Test','active','unused',now(),now())`, userID, userID[:8]+"@example.test"); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `INSERT INTO workspaces(id,name,is_public,created_at,organization_id,region,status,revision,updated_at) VALUES($1,'Custom Test',false,now(),$2,'test','active',1,now())`, workspaceID, identity.DefaultOrganizationID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM workspaces WHERE id=$1`, workspaceID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id=$1`, userID)
	})
	now := time.Now().UTC()
	connector, err := repository.SaveConnector(t.Context(), customconnector.ConnectorRecord{Connector: customconnector.Connector{ID: "internal-sso", WorkspaceID: workspaceID, Name: "Internal SSO", EnvironmentName: "INTERNAL_SSO_TOKEN", AuthorizationURL: "https://auth.example/authorize", TokenURL: "https://auth.example/token", ClientID: "client", Scopes: []string{"read"}, Exposed: true, UpdatedBy: userID, UpdatedAt: now}}, &customconnector.TokenEnvelope{Ciphertext: "encrypted-client", KeyVersion: "v1"}, 0)
	if err != nil || connector.Revision != 1 {
		t.Fatalf("connector = %#v err=%v", connector, err)
	}
	state := sha256.Sum256([]byte("state-" + userID))
	transaction := customconnector.AuthorizationTransaction{ID: "oauth-" + userID[:8], StateHash: state[:], Verifier: customconnector.TokenEnvelope{Ciphertext: "encrypted-verifier", KeyVersion: "v1"}, WorkspaceID: workspaceID, ConnectorID: connector.ID, ConnectorRevision: connector.Revision, OwnerUserID: userID, RedirectURI: "https://old.example/auth/custom-connectors/callback", CreatedAt: now, ExpiresAt: now.Add(time.Minute)}
	if err = repository.CreateAuthorization(t.Context(), transaction); err != nil {
		t.Fatal(err)
	}
	first, err := repository.ConsumeAuthorization(t.Context(), state[:], now)
	if err != nil || first.RedirectURI != transaction.RedirectURI {
		t.Fatalf("redirect URI = %q, err=%v", first.RedirectURI, err)
	}
	if _, err = repository.ConsumeAuthorization(t.Context(), state[:], now); !errors.Is(err, customconnector.ErrAuthorization) {
		t.Fatalf("replay error = %v", err)
	}
	updated := now.Add(time.Second)
	authorization, err := repository.SaveAuthorization(t.Context(), customconnector.AuthorizationRecord{AuthorizationStatus: customconnector.AuthorizationStatus{ConnectorID: connector.ID, WorkspaceID: workspaceID, Name: connector.Name, EnvironmentName: connector.EnvironmentName, Configured: true, GrantedScopes: []string{"read"}, UpdatedAt: &updated}, OwnerUserID: userID, Token: customconnector.TokenEnvelope{Ciphertext: "encrypted-token", KeyVersion: "v1"}}, 0)
	if err != nil || authorization.Revision != 1 {
		t.Fatalf("authorization = %#v err=%v", authorization, err)
	}
	if _, err = repository.SaveAuthorization(t.Context(), authorization, 0); !errors.Is(err, customconnector.ErrRevisionConflict) {
		t.Fatalf("stale save error = %v", err)
	}
	if claimed, claimErr := repository.ClaimRefresh(t.Context(), authorization, now); claimErr != nil || !claimed {
		t.Fatal(claimed, claimErr)
	}
	second, _ := customconnector.NewPostgresRepository(pool)
	if claimed, claimErr := second.ClaimRefresh(t.Context(), authorization, now); claimErr != nil || claimed {
		t.Fatal("another customconnector.ServiceImpl replayed the refresh claim", claimErr)
	}
	// 回调已开始时固定 CAS 版本，撤权后尚未消费的 state 则直接失效。
	consumingState := sha256.Sum256([]byte("consuming-" + userID))
	transaction.ID, transaction.StateHash = "consuming-"+userID, consumingState[:]
	if err = repository.CreateAuthorization(t.Context(), transaction); err != nil {
		t.Fatal(err)
	}
	consumed, err := second.ConsumeAuthorization(t.Context(), consumingState[:], now)
	if err != nil || consumed.AuthorizationRevision != 1 {
		t.Fatal("callback did not pin authorization revision", err)
	}
	pendingState := sha256.Sum256([]byte("pending-" + userID))
	transaction.ID, transaction.StateHash = "pending-"+userID, pendingState[:]
	if err = repository.CreateAuthorization(t.Context(), transaction); err != nil {
		t.Fatal(err)
	}
	observed, readErr := repository.GetAuthorization(t.Context(), userID, workspaceID, connector.ID)
	if readErr != nil || observed.RefreshStartedAt == nil || observed.ObservedAt.IsZero() {
		t.Fatal("refresh claim is not durable", readErr)
	}
	revoked, err := repository.RevokeAuthorization(t.Context(), userID, workspaceID, connector.ID, 1, now.Add(2*time.Second))
	if err != nil || revoked.Configured || revoked.Revision != 2 || revoked.Token.Ciphertext != "" {
		t.Fatalf("revoked = %#v err=%v", revoked, err)
	}
	if _, err = second.ConsumeAuthorization(t.Context(), pendingState[:], now); !errors.Is(err, customconnector.ErrAuthorization) {
		t.Fatal("revoked pending callback remained usable", err)
	}
	if _, err = second.SaveAuthorization(t.Context(), authorization, consumed.AuthorizationRevision); !errors.Is(err, customconnector.ErrRevisionConflict) {
		t.Fatal("in-flight callback restored revoked grant", err)
	}
	var configured bool
	var ciphertext *string
	if err = pool.QueryRow(t.Context(), `SELECT configured,ciphertext FROM custom_connector.user_authorization_revisions WHERE owner_user_id=$1 AND workspace_id=$2 AND connector_id=$3 AND revision=2`, userID, workspaceID, connector.ID).Scan(&configured, &ciphertext); err != nil || configured || ciphertext != nil {
		t.Fatalf("revocation revision configured=%t ciphertext=%v err=%v", configured, ciphertext, err)
	}
	// OAuth provider 可以省略 scope，空集合仍须按 [] 而非 SQL NULL 保存。
	authorization.GrantedScopes = customconnector.CloneStrings(nil)
	if _, err = repository.SaveAuthorization(t.Context(), authorization, 2); err != nil {
		t.Fatal("empty granted scopes could not be persisted", err)
	}
	config := pool.Config()
	config.MaxConns = 1
	singlePool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer singlePool.Close()
	single, _ := customconnector.NewPostgresRepository(singlePool)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if _, err = single.RevokeAuthorization(ctx, userID, workspaceID, connector.ID, 1, now); !errors.Is(err, customconnector.ErrRevisionConflict) || ctx.Err() != nil {
		t.Fatal("stale revoke held the only pool connection", err)
	}
}

func customTestUUID(t *testing.T) string {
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
