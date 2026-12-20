package gitconnector_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	gitconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/gitconnectortest"
)

func TestOAuthTokenResponseScopeAndValidation(t *testing.T) {
	tests := []struct {
		name     string
		provider gitconnector.Provider
		body     string
		valid    bool
	}{
		{"github scope", gitconnector.ProviderGitHub, `{"access_token":"token","token_type":"bearer","scope":"repo,read:user"}`, true},
		{"github normalized scope", gitconnector.ProviderGitHub, `{"access_token":"token","token_type":"bearer","scope":"repo,user"}`, true},
		{"github insufficient", gitconnector.ProviderGitHub, `{"access_token":"token","token_type":"bearer","scope":"read:user"}`, false},
		{"gitlab scope", gitconnector.ProviderGitLab, `{"access_token":"token","token_type":"bearer","scope":"api write_repository read_user"}`, true},
		{"gitlab insufficient", gitconnector.ProviderGitLab, `{"access_token":"token","token_type":"bearer","scope":"read_user"}`, false},
		{"missing token", gitconnector.ProviderGitHub, `{"token_type":"bearer"}`, false},
		{"wrong token type", gitconnector.ProviderGitHub, `{"access_token":"token","token_type":"basic"}`, false},
		{"invalid expiry", gitconnector.ProviderGitHub, `{"access_token":"token","token_type":"bearer","expires_in":0}`, false},
		{"malformed", gitconnector.ProviderGitHub, `{`, false},
		{"oversize", gitconnector.ProviderGitHub, strings.Repeat("x", 65537), false},
	}
	r := gitconnector.NewService(gitconnectortest.NewMemoryRepository(), nil)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := &http.Response{StatusCode: 200, Body: http.NoBody}
			resp.Body = io.NopCloser(strings.NewReader(tc.body))
			tokens, err := gitconnector.DecodeOAuthResponse(r, tc.provider, resp)
			if tc.valid && (err != nil || tokens.AccessToken != "token") {
				t.Fatalf("valid token: %v", err)
			}
			if !tc.valid && !errors.Is(err, gitconnector.ErrOAuthAuthorization) {
				t.Fatalf("invalid token accepted: %v", err)
			}
		})
	}
}

func TestOAuthConfigPermissionsAndInvalidation(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = fmt.Fprint(w, `{"access_token":"token","token_type":"bearer"}`)
	}))
	defer server.Close()
	repo := gitconnectortest.NewMemoryRepository()
	keys, _ := llmgateway.NewAESKeyProvider("v1", []byte("0123456789abcdef0123456789abcdef"))
	r := gitconnector.NewService(repo, keys, gitconnector.WithHTTPClient(server.Client()), gitconnector.WithOAuthSettings(gitconnector.OAuthSettings{ResolveRedirectURI: func(context.Context) (string, error) { return "https://console.example/callback", nil }}))
	admin := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	member := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "user-a"})
	connector := gitconnector.Connector{ID: "company", Name: "Company", Provider: gitconnector.ProviderGitLab, BaseURL: server.URL, Enabled: true}
	if err := r.Bootstrap(admin, connector); err != nil {
		t.Fatal(err)
	}
	if _, err := r.OAuthConfigStatus(member, "company"); !errors.Is(err, gitconnector.ErrForbidden) {
		t.Fatalf("member status: %v", err)
	}
	if _, err := r.SaveOAuthConfig(member, gitconnector.SaveOAuthConfigRequest{}); !errors.Is(err, gitconnector.ErrForbidden) {
		t.Fatalf("member save: %v", err)
	}
	if _, err := r.OAuthConfigStatus(admin, "invalid id"); !errors.Is(err, gitconnector.ErrInvalid) {
		t.Fatalf("invalid id: %v", err)
	}
	status, err := r.OAuthConfigStatus(admin, "company")
	if err != nil || status.SecretConfigured || status.Revision != 0 {
		t.Fatalf("unconfigured: %#v %v", status, err)
	}
	if _, err = r.BeginAuthorization(member, "company", "/"); !errors.Is(err, gitconnector.ErrSecretUnavailable) {
		t.Fatalf("unconfigured begin: %v", err)
	}
	secret := "secret"
	request := gitconnector.SaveOAuthConfigRequest{ConnectorID: "company", ClientID: "client", ClientSecret: &secret}
	if _, err = r.SaveOAuthConfig(admin, request); err != nil {
		t.Fatal(err)
	}
	status, err = r.OAuthConfigStatus(admin, "company")
	if err != nil || !status.SecretConfigured || status.Revision != 1 || status.RedirectURI != "https://console.example/callback" {
		t.Fatalf("configured %#v %v", status, err)
	}
	if _, err = r.SaveOAuthConfig(admin, request); !errors.Is(err, gitconnector.ErrRevisionConflict) {
		t.Fatalf("stale config save: %v", err)
	}
	a, err := r.BeginAuthorization(member, "company", "/settings")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(a.AuthorizationURL)
	if _, err = r.FinishAuthorizationCallback(member, u.Query().Get("state"), "code", nil); err != nil {
		t.Fatal(err)
	}
	request.ExpectedRevision = 1
	if _, err = r.SaveOAuthConfig(admin, request); err != nil {
		t.Fatal(err)
	}
	statuses, err := r.StatusCurrent(member, "company")
	if err != nil || len(statuses) != 1 || !statuses[0].NeedsReauthorization || statuses[0].Configured {
		t.Fatalf("changed config status: %#v %v", statuses, err)
	}
	if _, err = r.ResolveForAgent(context.Background(), "user-a"); !errors.Is(err, gitconnector.ErrSecretUnavailable) {
		t.Fatalf("changed config resolution: %v", err)
	}
	pending, err := r.BeginAuthorization(member, "company", "/settings")
	if err != nil {
		t.Fatal(err)
	}
	pendingURL, _ := url.Parse(pending.AuthorizationURL)
	connector, err = repo.GetConnector(context.Background(), "company")
	if err != nil {
		t.Fatal(err)
	}
	connector.BaseURL = "https://different.example"
	connector.APIBaseURL = "https://different.example/api/v4"
	if _, err = r.Save(admin, gitconnector.SaveRequest{Connector: connector, ExpectedRevision: connector.Revision}); err != nil {
		t.Fatal(err)
	}
	outcome, err := r.FinishAuthorizationCallback(member, pendingURL.Query().Get("state"), "code", nil)
	if !errors.Is(err, gitconnector.ErrOAuthAuthorization) || outcome.ReturnTo != "/settings" {
		t.Fatalf("definition change callback: %#v %v", outcome, err)
	}
	status, err = r.OAuthConfigStatus(admin, "company")
	if err != nil || status.SecretConfigured {
		t.Fatalf("changed definition: %#v %v", status, err)
	}
	if _, err = r.BeginAuthorization(member, "company", "/"); !errors.Is(err, gitconnector.ErrSecretUnavailable) {
		t.Fatalf("changed definition begin: %v", err)
	}
	if _, err = r.FinishAuthorizationCallback(member, "short", "code", nil); !errors.Is(err, gitconnector.ErrOAuthAuthorization) {
		t.Fatalf("malformed state: %v", err)
	}
}

func TestOAuthRefreshFailureFailsClosed(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_ = req.ParseForm()
		if req.Form.Get("grant_type") == "refresh_token" {
			http.Error(w, "secret in upstream error", http.StatusUnauthorized)
			return
		}
		_, _ = fmt.Fprint(w, `{"access_token":"expired-token","refresh_token":"refresh","token_type":"bearer","expires_in":10}`)
	}))
	defer server.Close()
	repo := gitconnectortest.NewMemoryRepository()
	keys, _ := llmgateway.NewAESKeyProvider("v1", []byte("0123456789abcdef0123456789abcdef"))
	r := gitconnector.NewService(repo, keys, gitconnector.WithHTTPClient(server.Client()), gitconnector.WithOAuthSettings(gitconnector.OAuthSettings{RedirectURI: "https://console.example/cb"}))
	admin := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	member := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "user-a"})
	if err := r.Bootstrap(admin, gitconnector.Connector{ID: "company", Name: "Company", Provider: gitconnector.ProviderGitLab, BaseURL: server.URL, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	secret := "client-secret"
	if _, err := r.SaveOAuthConfig(admin, gitconnector.SaveOAuthConfigRequest{ConnectorID: "company", ClientID: "client", ClientSecret: &secret}); err != nil {
		t.Fatal(err)
	}
	a, err := r.BeginAuthorization(member, "company", "/settings")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(a.AuthorizationURL)
	if _, err = r.FinishAuthorizationCallback(member, u.Query().Get("state"), "code", nil); err != nil {
		t.Fatal(err)
	}
	if _, err = r.ResolveForAgent(context.Background(), "user-a"); !errors.Is(err, gitconnector.ErrSecretUnavailable) || strings.Contains(err.Error(), "secret") {
		t.Fatalf("refresh failure: %v", err)
	}
	status, err := r.StatusCurrent(member, "company")
	if err != nil || status[0].Revision != 1 {
		t.Fatalf("revision after failure: %#v %v", status, err)
	}
}

func TestOAuthRefreshWithoutRefreshToken(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.FormValue("code") == "insufficient" {
			_, _ = fmt.Fprint(w, `{"access_token":"inadequate","token_type":"bearer","scope":"read_user"}`)
			return
		}
		_, _ = fmt.Fprint(w, `{"access_token":"short-lived","token_type":"bearer","expires_in":10}`)
	}))
	defer server.Close()
	repo := gitconnectortest.NewMemoryRepository()
	keys, _ := llmgateway.NewAESKeyProvider("v1", []byte("0123456789abcdef0123456789abcdef"))
	r := gitconnector.NewService(repo, keys, gitconnector.WithHTTPClient(server.Client()), gitconnector.WithOAuthSettings(gitconnector.OAuthSettings{RedirectURI: "https://console.example/cb"}))
	admin := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	member := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "user-a"})
	if err := r.Bootstrap(admin, gitconnector.Connector{ID: "company", Name: "Company", Provider: gitconnector.ProviderGitLab, BaseURL: server.URL, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	secret := "client-secret"
	if _, err := r.SaveOAuthConfig(admin, gitconnector.SaveOAuthConfigRequest{ConnectorID: "company", ClientID: "client", ClientSecret: &secret}); err != nil {
		t.Fatal(err)
	}
	a, err := r.BeginAuthorization(member, "company", "/settings")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(a.AuthorizationURL)
	if _, err = r.FinishAuthorizationCallback(member, u.Query().Get("state"), "insufficient", nil); !errors.Is(err, gitconnector.ErrOAuthAuthorization) {
		t.Fatalf("insufficient scope: %v", err)
	}
	a, err = r.BeginAuthorization(member, "company", "/settings")
	if err != nil {
		t.Fatal(err)
	}
	u, _ = url.Parse(a.AuthorizationURL)
	if _, err = r.FinishAuthorizationCallback(member, u.Query().Get("state"), "code", nil); err != nil {
		t.Fatal(err)
	}
	if _, err = r.ResolveForAgent(context.Background(), "user-a"); !errors.Is(err, gitconnector.ErrSecretUnavailable) {
		t.Fatalf("expired token without refresh: %v", err)
	}
}

func TestOAuthMemoryRepositoryRejectsStaleTransactionsAndMutation(t *testing.T) {
	repo := gitconnectortest.NewMemoryRepository()
	ctx := context.Background()
	connector, err := repo.SaveConnector(ctx, gitconnector.Connector{ID: "company", Name: "Company", Provider: gitconnector.ProviderGitHub, BaseURL: "https://github.com", Enabled: true}, 0)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := repo.SaveOAuthConfig(ctx, gitconnector.OAuthConfigRecord{ConnectorID: connector.ID, ClientID: "client"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	tx := gitconnector.OAuthTransactionRecord{StateHash: "unique", UserID: "user-a", ConnectorID: connector.ID, ConnectorRevision: connector.Revision, ConfigRevision: cfg.Revision}
	if err = repo.SaveOAuthTransaction(ctx, tx); err != nil {
		t.Fatal(err)
	}
	if err = repo.SaveOAuthTransaction(ctx, tx); !errors.Is(err, gitconnector.ErrRevisionConflict) {
		t.Fatalf("duplicate state: %v", err)
	}
	stale := tx
	stale.ConfigRevision++
	cred := gitconnector.EncryptedCredential{UserID: "user-a", ConnectorID: connector.ID, Configured: true, AuthorizationType: "oauth"}
	if _, err = repo.CompleteOAuthCredential(ctx, stale, cred); !errors.Is(err, gitconnector.ErrRevisionConflict) {
		t.Fatalf("stale app callback: %v", err)
	}
	noop := func(v gitconnector.EncryptedCredential) (gitconnector.EncryptedCredential, error) { return v, nil }
	if _, err = repo.MutateOAuthCredential(ctx, connector, cfg.Revision, cred, noop); !errors.Is(err, gitconnector.ErrNotFound) {
		t.Fatalf("missing credential: %v", err)
	}
	if _, err = repo.MutateOAuthCredential(ctx, connector, cfg.Revision+1, cred, noop); !errors.Is(err, gitconnector.ErrRevisionConflict) {
		t.Fatalf("stale app mutation: %v", err)
	}
	cred, err = repo.CompleteOAuthCredential(ctx, tx, cred)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repo.MutateOAuthCredential(ctx, connector, cfg.Revision, cred, func(v gitconnector.EncryptedCredential) (gitconnector.EncryptedCredential, error) {
		return v, gitconnector.ErrSecretUnavailable
	}); !errors.Is(err, gitconnector.ErrSecretUnavailable) {
		t.Fatalf("mutation failure: %v", err)
	}
	if _, err = repo.DeleteCredential(ctx, "user-a", connector.ID, 1, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err = repo.MutateOAuthCredential(ctx, connector, cfg.Revision, cred, noop); !errors.Is(err, gitconnector.ErrRevisionConflict) {
		t.Fatalf("revoked mutation: %v", err)
	}
}

func TestOAuthStatusMarksExpiredOrRefreshFailedAsNeedsReauthorizationAndSkipsUsable(t *testing.T) {
	mode := "expired-no-refresh"
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if err := r.ParseForm(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		switch r.Form.Get("grant_type") {
		case "refresh_token":
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
		default:
			switch mode {
			case "expired-no-refresh":
				_, _ = io.WriteString(w, `{"access_token":"short-tok","token_type":"bearer","scope":"repo,read:user","expires_in":30}`)
			case "refresh-fails":
				_, _ = io.WriteString(w, `{"access_token":"short-tok-2","refresh_token":"bad-rt","token_type":"bearer","scope":"repo,read:user","expires_in":30}`)
			default:
				_, _ = io.WriteString(w, `{"access_token":"fresh-tok","refresh_token":"good-rt","token_type":"bearer","scope":"repo,read:user","expires_in":3600}`)
			}
		}
	}))
	defer server.Close()

	repo := gitconnectortest.NewMemoryRepository()
	keys, _ := llmgateway.NewAESKeyProvider("v1", []byte("0123456789abcdef0123456789abcdef"))
	r := gitconnector.NewService(repo, keys, gitconnector.WithHTTPClient(server.Client()), gitconnector.WithOAuthSettings(gitconnector.OAuthSettings{RedirectURI: "https://console.example/cb"}))
	admin := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	member := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "user-a"})
	if err := r.Bootstrap(admin, gitconnector.Connector{ID: "github-com", Name: "GitHub", Provider: gitconnector.ProviderGitHub, BaseURL: server.URL, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := r.Bootstrap(admin, gitconnector.Connector{ID: "gitlab-healthy", Name: "GitLab", Provider: gitconnector.ProviderGitLab, BaseURL: "https://gitlab.example.com", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	secret := "client-secret"
	if _, err := r.SaveOAuthConfig(admin, gitconnector.SaveOAuthConfigRequest{ConnectorID: "github-com", ClientID: "client", ClientSecret: &secret}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SetCurrent(member, gitconnector.SetCredentialRequest{ConnectorID: "gitlab-healthy", Token: "healthy-pat"}); err != nil {
		t.Fatal(err)
	}
	authorize := func() {
		a, err := r.BeginAuthorization(member, "github-com", "/settings")
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(a.AuthorizationURL)
		if _, err = r.FinishAuthorizationCallback(member, u.Query().Get("state"), "code", nil); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Expired without refresh token: StatusCurrent immediately reports NeedsReauthorization.
	authorize()
	statuses, err := r.StatusCurrent(member, "github-com")
	if err != nil || len(statuses) != 1 || statuses[0].Configured || !statuses[0].NeedsReauthorization {
		t.Fatalf("expected NeedsReauthorization for expired token without refresh: %+v err=%v", statuses, err)
	}
	usable, err := r.ResolveUsableForAgent(context.Background(), "user-a")
	if err != nil || len(usable) != 1 || usable[0].Token != "healthy-pat" {
		t.Fatalf("expected healthy connector only from ResolveUsableForAgent: %+v err=%v", usable, err)
	}

	// 2. Refresh token fails: marked NeedsReauthorization after failed refresh, re-auth clears it.
	mode = "refresh-fails"
	authorize()
	usable, err = r.ResolveUsableForAgent(context.Background(), "user-a")
	if err != nil || len(usable) != 1 || usable[0].Token != "healthy-pat" {
		t.Fatalf("expected failed-refresh connector skipped: %+v err=%v", usable, err)
	}
	statuses, err = r.StatusCurrent(member, "github-com")
	if err != nil || len(statuses) != 1 || statuses[0].Configured || !statuses[0].NeedsReauthorization {
		t.Fatalf("expected NeedsReauthorization after failed refresh: %+v err=%v", statuses, err)
	}
	mode = "healthy"
	authorize()
	statuses, err = r.StatusCurrent(member, "github-com")
	if err != nil || len(statuses) != 1 || !statuses[0].Configured || statuses[0].NeedsReauthorization {
		t.Fatalf("expected reauthorization to restore configured status: %+v err=%v", statuses, err)
	}
}
