package gitconnector_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	gitconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/gitconnectortest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/resilience"
)

func TestBreakerWrappedHTTPClientSupportsOAuthAndMergeRequests(t *testing.T) {
	t.Run("oauth token exchange and redirect rejection", func(t *testing.T) {
		redirectTarget := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			t.Error("OAuth redirect target should not be requested")
			w.WriteHeader(http.StatusOK)
		}))
		defer redirectTarget.Close()

		var redirectNext bool
		var challenge string
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if redirectNext {
				http.Redirect(w, req, redirectTarget.URL, http.StatusFound)
				return
			}
			if err := req.ParseForm(); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			h := sha256.Sum256([]byte(req.Form.Get("code_verifier")))
			if base64.RawURLEncoding.EncodeToString(h[:]) != challenge {
				t.Error("PKCE mismatch")
			}
			_, _ = fmt.Fprint(w, `{"access_token":"breaker-access","refresh_token":"breaker-refresh","token_type":"bearer","expires_in":3600}`)
		}))
		defer server.Close()

		repo := gitconnectortest.NewMemoryRepository()
		keys, _ := llmgateway.NewAESKeyProvider("test", []byte("0123456789abcdef0123456789abcdef"))
		breakerClient := gitconnector.WithCircuitBreaker(resilience.BreakerConfig{}, server.Client())
		registry := gitconnector.NewService(repo, keys, gitconnector.WithHTTPClient(breakerClient), gitconnector.WithOAuthSettings(gitconnector.OAuthSettings{RedirectURI: "https://console.example/callback"}))
		admin := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
		member := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "user-a"})
		if err := registry.Bootstrap(admin, gitconnector.Connector{ID: "github-com", Name: "GitHub", Provider: gitconnector.ProviderGitHub, BaseURL: server.URL, APIBaseURL: server.URL, Enabled: true}); err != nil {
			t.Fatal(err)
		}
		secret := "app-secret"
		if _, err := registry.SaveOAuthConfig(admin, gitconnector.SaveOAuthConfigRequest{ConnectorID: "github-com", ClientID: "client", ClientSecret: &secret}); err != nil {
			t.Fatal(err)
		}

		auth, err := registry.BeginAuthorization(member, "github-com", "/connectors")
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(auth.AuthorizationURL)
		challenge = u.Query().Get("code_challenge")
		outcome, err := registry.FinishAuthorizationCallback(member, u.Query().Get("state"), "code", nil)
		if err != nil || outcome.CredentialRevision != 1 {
			t.Fatalf("expected breaker-wrapped OAuth exchange to succeed, outcome=%+v err=%v", outcome, err)
		}

		redirectNext = true
		auth2, err := registry.BeginAuthorization(member, "github-com", "/connectors")
		if err != nil {
			t.Fatal(err)
		}
		u2, _ := url.Parse(auth2.AuthorizationURL)
		if _, err := registry.FinishAuthorizationCallback(member, u2.Query().Get("state"), "code", nil); !errors.Is(err, gitconnector.ErrOAuthAuthorization) {
			t.Fatalf("expected OAuth redirect to be rejected, got %v", err)
		}
	})

	t.Run("read and create merge request", func(t *testing.T) {
		var redirectNext bool
		payload := publicationResponse(gitconnector.ProviderGitHub, publicationHead, "skybot/thread", "main", "a/b")
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if redirectNext {
				http.Redirect(w, r, "https://example.com/other", http.StatusFound)
				return
			}
			switch {
			case r.Method == http.MethodGet && r.URL.EscapedPath() == "/repos/a/b/pulls/1":
				_, _ = fmt.Fprint(w, `{"number":1,"html_url":"https://example.com/a/b/pull/1","title":"test","state":"open","created_at":"2024-01-01T00:00:00Z","updated_at":"2024-01-01T00:00:00Z","base":{"repo":{"full_name":"a/b"}}}`)
			case strings.Contains(r.URL.Path, "/branches/"):
				_, _ = fmt.Fprintf(w, `{"commit":{"sha":%q}}`, publicationHead)
			case r.Method == http.MethodGet:
				_, _ = fmt.Fprint(w, "[]")
			case r.Method == http.MethodPost:
				w.WriteHeader(http.StatusCreated)
				_, _ = fmt.Fprint(w, payload)
			}
		}))
		defer server.Close()

		repo := gitconnectortest.NewMemoryRepository()
		keys, _ := llmgateway.NewAESKeyProvider("test", []byte("0123456789abcdef0123456789abcdef"))
		breakerClient := gitconnector.WithCircuitBreaker(resilience.BreakerConfig{}, server.Client())
		registry := gitconnector.NewService(repo, keys, gitconnector.WithHTTPClient(breakerClient))
		cred := gitconnector.ResolvedCredential{Selection: gitconnector.Selection{Provider: gitconnector.ProviderGitHub, RepositoryAuthority: "example.com:443"}, BaseURL: "https://example.com", APIBaseURL: server.URL, Secret: "token"}

		got, err := registry.ReadMergeRequest(context.Background(), cred, "https://example.com/a/b", 1)
		if err != nil || got.Number != 1 {
			t.Fatalf("ReadMergeRequest failed with breaker client: got=%+v err=%v", got, err)
		}
		pub, err := registry.CreateMergeRequest(context.Background(), cred, gitconnector.MergeRequestPublication{RepositoryURL: "https://example.com/a/b.git", Branch: "skybot/thread", BaseBranch: "main", Head: publicationHead, Title: "Change"})
		if err != nil || pub.Number != 7 {
			t.Fatalf("CreateMergeRequest failed with breaker client: pub=%+v err=%v", pub, err)
		}

		redirectNext = true
		if _, err := registry.ReadMergeRequest(context.Background(), cred, "https://example.com/a/b", 1); !errors.Is(err, gitconnector.ErrRemoteUnavailable) {
			t.Fatalf("expected ReadMergeRequest redirect rejection, got %v", err)
		}
		if _, err := registry.CreateMergeRequest(context.Background(), cred, gitconnector.MergeRequestPublication{RepositoryURL: "https://example.com/a/b.git", Branch: "skybot/thread", BaseBranch: "main", Head: publicationHead, Title: "Change"}); !errors.Is(err, gitconnector.ErrRemoteUnavailable) {
			t.Fatalf("expected CreateMergeRequest redirect rejection, got %v", err)
		}
	})
}
