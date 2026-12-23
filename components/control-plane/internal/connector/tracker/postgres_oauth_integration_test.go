package trackerconnector_test

import (
	"errors"
	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	"testing"
	"time"
)

// TestPostgresJiraOAuthPersistence 覆盖 002 迁移后的持久化：provider CHECK 放开
// jira、OAuth app 配置 CAS/加密、一次性事务与授权生命周期。
func TestPostgresJiraOAuthPersistence(t *testing.T) {
	pool, repository, userID := newTrackerPostgres(t)
	ctx := t.Context()
	registry := trackerconnector.NewService(repository, newTestKeys(t), trackerconnector.WithOAuthSettings(trackerconnector.OAuthSettings{
		RedirectURI:            "https://fusion.example/api/v1/tracker-connectors/oauth/callback",
		AuthorizeURL:           "https://auth.example/authorize",
		TokenURL:               "https://auth.example/token",
		AccessibleResourcesURL: "https://auth.example/resources",
		JiraAPIBaseURL:         "https://api.example/ex/jira",
	}))
	saveJiraConnector(t, registry, "jira-acme")
	if _, err := pool.Exec(ctx, `INSERT INTO tracker_connectors(id,name,provider,base_url,api_base_url,enabled,revision) VALUES('bad','Bad','github','https://x.example','https://x.example',true,1)`); err == nil {
		t.Fatal("provider CHECK accepted an unknown provider")
	}

	status, err := registry.SaveOAuthConfig(adminContext(), trackerconnector.SaveOAuthConfigRequest{ConnectorID: "jira-acme", ClientID: "client-1", ClientSecret: "client-secret-1"})
	if err != nil || !status.SecretConfigured || status.Revision != 1 {
		t.Fatalf("SaveOAuthConfig = %#v, %v", status, err)
	}
	record, err := repository.GetOAuthConfig(ctx, "jira-acme")
	if err != nil || record.ClientSecretCiphertext == "" || record.WrappedDEK == "" || record.KeyVersion != "test-v1" {
		t.Fatalf("stored OAuth config = %#v, %v", record, err)
	}
	config, err := registry.GetOAuthConfig(adminContext(), "jira-acme")
	if err != nil || config.ClientSecret != "client-secret-1" {
		t.Fatalf("decrypted OAuth config = %#v, %v", config, err)
	}
	if _, err = registry.SaveOAuthConfig(adminContext(), trackerconnector.SaveOAuthConfigRequest{ConnectorID: "jira-acme", ClientID: "client-2", ClientSecret: "client-secret-2", ExpectedRevision: 1}); err != nil {
		t.Fatalf("rotate OAuth config error = %v", err)
	}

	user := workspaceUserContext(userID)
	begin, err := registry.BeginAuthorization(user, "jira-acme", "w", "/back")
	if err != nil || begin.AuthorizationURL == "" {
		t.Fatalf("BeginAuthorization = %#v, %v", begin, err)
	}
	state := authorizationState(t, begin)
	stateHash := trackerconnector.HashOAuthState(state)
	var stored int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM tracker_oauth_transactions WHERE state_hash=$1`, stateHash).Scan(&stored); err != nil || stored != 1 {
		t.Fatalf("transaction rows = %d, %v", stored, err)
	}
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM tracker_oauth_transactions WHERE state_hash=$1`, state).Scan(&stored); err != nil || stored != 0 {
		t.Fatalf("plaintext state was stored: %d, %v", stored, err)
	}
	transaction, err := repository.TakeOAuthTransaction(ctx, stateHash)
	if err != nil || transaction.ConnectorID != "jira-acme" || transaction.WorkspaceID != "w" || transaction.ReturnTo != "/back" {
		t.Fatalf("taken transaction = %#v, %v", transaction, err)
	}
	if _, err = repository.TakeOAuthTransaction(ctx, stateHash); !errors.Is(err, trackerconnector.ErrNotFound) {
		t.Fatalf("transaction was not consumed once: %v", err)
	}

	tokens := trackerconnector.OAuthTokenSet{AccessToken: "access-token-1", RefreshToken: "refresh-token-1", Scope: "read:jira-work offline_access", ExpiresAt: time.Now().UTC().Add(time.Hour)}
	grant, err := trackerconnector.SaveOAuthGrant(ctx, registry, "jira-acme", userID, "w", tokens, "cloud-1", "account-1", 0)
	if err != nil || grant.Revision != 1 || grant.CloudID != "cloud-1" {
		t.Fatalf("saveOAuthGrant = %#v, %v", grant, err)
	}
	decryptedTokens, err := trackerconnector.LoadOAuthGrantTokens(ctx, registry, "jira-acme", userID, "w")
	if err != nil || decryptedTokens.AccessToken != "access-token-1" || decryptedTokens.RefreshToken != "refresh-token-1" {
		t.Fatalf("decrypted grant = %#v, %v", decryptedTokens, err)
	}
	if _, err = trackerconnector.SaveOAuthGrant(ctx, registry, "jira-acme", userID, "w", tokens, "cloud-1", "account-1", 0); !errors.Is(err, trackerconnector.ErrRevisionConflict) {
		t.Fatalf("stale grant save error = %v", err)
	}
	rotated, err := trackerconnector.SaveOAuthGrant(ctx, registry, "jira-acme", userID, "w", tokens, "cloud-1", "account-1", grant.Revision)
	if err != nil || rotated.Revision != 2 {
		t.Fatalf("rotated grant = %#v, %v", rotated, err)
	}
	statuses, err := registry.ListGrantStatuses(user, "w")
	if err != nil || len(statuses) != 1 || !statuses[0].Authorized || statuses[0].Revision != 2 {
		t.Fatalf("grant statuses = %#v, %v", statuses, err)
	}
	if err = registry.RevokeGrant(user, "jira-acme", "w", rotated.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err = repository.GetOAuthGrant(ctx, "jira-acme", userID, "w"); !errors.Is(err, trackerconnector.ErrNotFound) {
		t.Fatalf("revoked grant still readable: %v", err)
	}
	if _, err = registry.ResolveGrantForIssue(user, "jira-acme", "w"); !errors.Is(err, trackerconnector.ErrSecretUnavailable) {
		t.Fatalf("resolved revoked grant: %v", err)
	}
}
