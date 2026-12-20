package trackerconnector_test

import (
	"context"
	"errors"
	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	"net/url"
	"strings"
	"testing"
	"time"
)

// TestBeginAuthorizationBuildsURLAndStoresHashedState 覆盖授权 URL 构造与事务
// 持久化：state/PKCE 只存哈希/密文，returnTo 与用户/工作区绑定。
func TestBeginAuthorizationBuildsURLAndStoresHashedState(t *testing.T) {
	server := newOAuthMockServer(t)
	registry, repository := newOAuthRegistry(t, server)
	const returnTo = "/fusion-agents/flows?tab=triggers"
	begin, state := beginAuthorization(t, registry, workspaceUserContext("user-a"), returnTo)
	parsed, err := url.Parse(begin.AuthorizationURL)
	if err != nil || parsed.Path != "/authorize" {
		t.Fatalf("authorization url = %q, %v", begin.AuthorizationURL, err)
	}
	query := parsed.Query()
	want := map[string]string{
		"audience": trackerconnector.JiraOAuthAudience, "client_id": "client-1", "scope": trackerconnector.JiraOAuthScopes,
		"redirect_uri":  "https://fusion.example/api/v1/tracker-connectors/oauth/callback",
		"response_type": "code", "prompt": "consent", "code_challenge_method": "S256",
	}
	for key, value := range want {
		if query.Get(key) != value {
			t.Fatalf("query %s = %q, want %q", key, query.Get(key), value)
		}
	}
	if len(query.Get("code_challenge")) != 43 || len(query.Get("state")) < 40 {
		t.Fatalf("pkce/state = %q / %q", query.Get("code_challenge"), query.Get("state"))
	}
	stateHash := trackerconnector.HashOAuthState(state)
	transaction, ok := repository.OAuthTransaction(stateHash)
	if !ok {
		t.Fatal("authorization transaction was not stored under the state hash")
	}
	if transaction.StateHash == state || transaction.ConnectorID != "jira-acme" || transaction.UserID != "user-a" ||
		transaction.WorkspaceID != "w" || transaction.ReturnTo != returnTo || !transaction.ExpiresAt.Equal(begin.ExpiresAt) {
		t.Fatalf("transaction = %#v", transaction)
	}
	if strings.Contains(transaction.VerifierCiphertext, query.Get("code_challenge")) || transaction.VerifierCiphertext == "" {
		t.Fatal("PKCE verifier was not encrypted")
	}
	verifier, err := trackerconnector.UnwrapOAuthSecret(t.Context(), registry, transaction.VerifierCiphertext, transaction.VerifierWrappedDEK,
		transaction.VerifierKeyVersion, trackerconnector.OAuthTransactionAAD(stateHash, "jira-acme", "user-a"))
	if err != nil || trackerconnector.CodeChallenge(verifier) != query.Get("code_challenge") {
		t.Fatalf("verifier = %q, %v", verifier, err)
	}
}

func TestAuthorizationPinsRedirectAcrossAddressChange(t *testing.T) {
	server := newOAuthMockServer(t)
	registry, _ := newOAuthRegistry(t, server)
	base := "https://old.example/callback"
	trackerconnector.OAuthPtr(registry).RedirectURI = ""
	trackerconnector.OAuthPtr(registry).ResolveRedirectURI = func(context.Context) (string, error) { return base, nil }
	begin, state := beginAuthorization(t, registry, workspaceUserContext("user-a"), "/")
	parsed, err := url.Parse(begin.AuthorizationURL)
	if err != nil || parsed.Query().Get("redirect_uri") != base {
		t.Fatalf("redirect=%q err=%v", begin.AuthorizationURL, err)
	}
	base = "https://new.example/callback"
	if _, err = registry.CompleteAuthorization(t.Context(), "jira-acme", state, "code"); err != nil {
		t.Fatal(err)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if len(server.tokenRequests) != 1 || server.tokenRequests[0].Get("redirect_uri") != "https://old.example/callback" {
		t.Fatalf("wrong token request: %v", server.tokenRequests)
	}
}

// TestBeginAuthorizationRejections 覆盖未认证、参数、connector、配置与 redirect URI
// 的拒绝路径。
func TestBeginAuthorizationRejections(t *testing.T) {
	server := newOAuthMockServer(t)
	registry, _ := newOAuthRegistry(t, server)
	cases := []struct {
		name      string
		ctx       context.Context
		returnTo  string
		connector string
		want      error
	}{
		{"unauthenticated", context.Background(), "", "jira-acme", trackerconnector.ErrForbidden},
		{"protocol relative returnTo", workspaceUserContext("user-a"), "//evil.example/x", "jira-acme", trackerconnector.ErrInvalid},
		{"absolute returnTo", workspaceUserContext("user-a"), "https://evil.example/x", "jira-acme", trackerconnector.ErrInvalid},
		{"control returnTo", workspaceUserContext("user-a"), "/ok\nx", "jira-acme", trackerconnector.ErrInvalid},
		{"invalid connector id", workspaceUserContext("user-a"), "", "BAD", trackerconnector.ErrInvalid},
		{"missing connector", workspaceUserContext("user-a"), "", "missing", trackerconnector.ErrNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := registry.BeginAuthorization(tc.ctx, tc.connector, "w", tc.returnTo); !errors.Is(err, tc.want) {
				t.Fatalf("BeginAuthorization() error = %v, want %v", err, tc.want)
			}
		})
	}
	if _, err := registry.BeginAuthorization(workspaceUserContext("user-a"), "jira-acme", "", ""); !errors.Is(err, trackerconnector.ErrInvalid) {
		t.Fatalf("empty workspace error = %v", err)
	}
	disabled := saveJiraConnectorWithState(t, registry, "jira-disabled", false)
	if disabled.Enabled {
		t.Fatal("fixture connector must be disabled")
	}
	if _, err := registry.BeginAuthorization(workspaceUserContext("user-a"), "jira-disabled", "w", ""); !errors.Is(err, trackerconnector.ErrNotFound) {
		t.Fatalf("disabled connector error = %v", err)
	}
	linear, _, _ := newTestRegistry(t)
	bootstrapLinear(t, linear)
	if _, err := linear.BeginAuthorization(workspaceUserContext("user-a"), "linear", "w", ""); !errors.Is(err, trackerconnector.ErrInvalid) {
		t.Fatalf("linear connector error = %v", err)
	}
	withoutRedirect, _, _ := newTestRegistry(t)
	saveJiraConnector(t, withoutRedirect, "jira-acme")
	saveJiraOAuthConfig(t, withoutRedirect, "jira-acme")
	if _, err := withoutRedirect.BeginAuthorization(workspaceUserContext("user-a"), "jira-acme", "w", ""); !errors.Is(err, trackerconnector.ErrUnavailable) {
		t.Fatalf("missing redirect URI error = %v", err)
	}
	withoutConfig, _, _ := newTestRegistry(t, trackerconnector.WithOAuthSettings(trackerconnector.OAuthSettings{RedirectURI: "https://fusion.example/cb"}))
	saveJiraConnector(t, withoutConfig, "jira-acme")
	if _, err := withoutConfig.BeginAuthorization(workspaceUserContext("user-a"), "jira-acme", "w", ""); !errors.Is(err, trackerconnector.ErrUnavailable) {
		t.Fatalf("missing OAuth config error = %v", err)
	}
}

// saveJiraConnectorWithState 保存指定启用状态的 jira connector。
func saveJiraConnectorWithState(t *testing.T, registry *trackerconnector.Registry, id string, enabled bool) trackerconnector.Connector {
	t.Helper()
	connector, err := registry.Save(adminContext(), trackerconnector.SaveRequest{Connector: trackerconnector.Connector{
		ID: id, Name: "Acme Jira", Provider: trackerconnector.ProviderJira, BaseURL: jiraSiteURL, Enabled: enabled,
	}})
	if err != nil {
		t.Fatal(err)
	}
	return connector
}

// TestCompleteAuthorizationExchangesCodeAndSavesGrant 覆盖 callback：消费 state、
// token 交换、cloud id 发现与加密授权保存。
func TestCompleteAuthorizationExchangesCodeAndSavesGrant(t *testing.T) {
	server := newOAuthMockServer(t)
	registry, repository := newOAuthRegistry(t, server)
	_, state := beginAuthorization(t, registry, workspaceUserContext("user-a"), "/back")
	completion, err := registry.CompleteAuthorization(t.Context(), "jira-acme", state, "code-1")
	if err != nil {
		t.Fatal(err)
	}
	if completion.CloudID != "cloud-1" || completion.AccountID != "account-42" || completion.ReturnTo != "/back" ||
		len(completion.Scopes) != 2 || completion.ExpiresAt.IsZero() {
		t.Fatalf("completion = %#v", completion)
	}
	request := server.lastTokenRequest()
	if request.Get("grant_type") != "authorization_code" || request.Get("code") != "code-1" ||
		request.Get("redirect_uri") != "https://fusion.example/api/v1/tracker-connectors/oauth/callback" || request.Get("code_verifier") == "" {
		t.Fatalf("token request = %#v", request)
	}
	if server.resourceAuthSet && server.resourceAuth != "Bearer "+server.accessToken {
		t.Fatalf("resources authorization = %q", server.resourceAuth)
	}
	grant, err := repository.GetOAuthGrant(t.Context(), "jira-acme", "user-a", "w")
	if err != nil || grant.CloudID != "cloud-1" || grant.AccountID != "account-42" || grant.Revision != 1 ||
		grant.Ciphertext == "" || grant.WrappedDEK == "" || !strings.Contains(grant.Scopes, "read:jira-work") {
		t.Fatalf("grant = %#v, %v", grant, err)
	}
	if _, err = repository.TakeOAuthTransaction(t.Context(), trackerconnector.HashOAuthState(state)); !errors.Is(err, trackerconnector.ErrNotFound) {
		t.Fatalf("transaction was not consumed once: %v", err)
	}
	if _, err = registry.CompleteAuthorization(t.Context(), "jira-acme", state, "code-1"); !errors.Is(err, trackerconnector.ErrInvalid) {
		t.Fatalf("replayed state error = %v", err)
	}
	tokens, err := trackerconnector.LoadOAuthGrantTokens(t.Context(), registry, "jira-acme", "user-a", "w")
	if err != nil || tokens.AccessToken != server.accessToken || tokens.RefreshToken != "refresh-token-1" {
		t.Fatalf("decrypted grant = %#v, %v", tokens, err)
	}
}

// TestCompleteAuthorizationFailureModes 覆盖过期 state、connector 不匹配、token
// 被拒、站点不可用与授权站点不匹配。
func TestCompleteAuthorizationFailureModes(t *testing.T) {
	t.Run("expired state", func(t *testing.T) {
		server := newOAuthMockServer(t)
		registry, _ := newOAuthRegistry(t, server)
		_, state := beginAuthorization(t, registry, workspaceUserContext("user-a"), "")
		base := time.Now()
		trackerconnector.SetNow(registry, func() time.Time { return base.Add(11 * time.Minute) })
		if _, err := registry.CompleteAuthorization(t.Context(), "jira-acme", state, "code-1"); !errors.Is(err, trackerconnector.ErrInvalid) {
			t.Fatalf("expired state error = %v", err)
		}
	})
	t.Run("connector mismatch", func(t *testing.T) {
		server := newOAuthMockServer(t)
		registry, _ := newOAuthRegistry(t, server)
		saveJiraConnector(t, registry, "jira-other")
		_, state := beginAuthorization(t, registry, workspaceUserContext("user-a"), "")
		if _, err := registry.CompleteAuthorization(t.Context(), "jira-other", state, "code-1"); !errors.Is(err, trackerconnector.ErrInvalid) {
			t.Fatalf("connector mismatch error = %v", err)
		}
	})
	t.Run("token endpoint rejects", func(t *testing.T) {
		server := newOAuthMockServer(t)
		registry, _ := newOAuthRegistry(t, server)
		server.setTokenResponse(400, "", "", 0)
		_, state := beginAuthorization(t, registry, workspaceUserContext("user-a"), "")
		if _, err := registry.CompleteAuthorization(t.Context(), "jira-acme", state, "code-1"); !errors.Is(err, trackerconnector.ErrRemoteUnauthorized) {
			t.Fatalf("token error = %v", err)
		}
	})
	t.Run("resources unavailable", func(t *testing.T) {
		server := newOAuthMockServer(t)
		registry, _ := newOAuthRegistry(t, server)
		server.setResourceResponse(500, nil)
		_, state := beginAuthorization(t, registry, workspaceUserContext("user-a"), "")
		if _, err := registry.CompleteAuthorization(t.Context(), "jira-acme", state, "code-1"); !errors.Is(err, trackerconnector.ErrRemoteUnavailable) {
			t.Fatalf("resources error = %v", err)
		}
	})
	t.Run("wrong site", func(t *testing.T) {
		server := newOAuthMockServer(t)
		registry, _ := newOAuthRegistry(t, server)
		server.setResourceResponse(200, []trackerconnector.AtlassianResource{{ID: "cloud-9", URL: "https://other.atlassian.net", Scopes: []string{"read:jira-work"}}})
		_, state := beginAuthorization(t, registry, workspaceUserContext("user-a"), "")
		if _, err := registry.CompleteAuthorization(t.Context(), "jira-acme", state, "code-1"); !errors.Is(err, trackerconnector.ErrRemoteUnauthorized) {
			t.Fatalf("wrong site error = %v", err)
		}
	})
	t.Run("invalid inputs", func(t *testing.T) {
		registry, _ := newOAuthRegistry(t, newOAuthMockServer(t))
		for _, input := range []struct{ state, code string }{{"short", "code-1"}, {strings.Repeat("s", 60), ""}} {
			if _, err := registry.CompleteAuthorization(t.Context(), "jira-acme", input.state, input.code); !errors.Is(err, trackerconnector.ErrInvalid) {
				t.Fatalf("invalid input error = %v", err)
			}
		}
	})
}
