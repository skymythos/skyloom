package gitconnector_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	gitconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/gitconnectortest"
)

func TestOAuthIssuerMatchesConfiguredAuthorizationServer(t *testing.T) {
	for _, tc := range []struct {
		name     string
		provider gitconnector.Provider
		baseURL  string
		issuer   string
		valid    bool
	}{
		{"github", gitconnector.ProviderGitHub, "https://github.com", "https://github.com/login/oauth", true},
		{"github-default-port", gitconnector.ProviderGitHub, "https://github.com:443/", "https://github.com/login/oauth", true},
		{"github-enterprise", gitconnector.ProviderGitHub, "https://git.example:8443/", "https://git.example:8443/login/oauth", true},
		{"github-wrong-path", gitconnector.ProviderGitHub, "https://github.com", "https://github.com", false},
		{"github-lookalike", gitconnector.ProviderGitHub, "https://github.com", "https://github.com.evil.example/login/oauth", false},
		{"github-trailing-slash", gitconnector.ProviderGitHub, "https://github.com", "https://github.com/login/oauth/", false},
		{"github-issuer-port", gitconnector.ProviderGitHub, "https://github.com", "https://github.com:443/login/oauth", false},
		{"github-issuer-query", gitconnector.ProviderGitHub, "https://github.com", "https://github.com/login/oauth?x=1", false},
		{"github-empty", gitconnector.ProviderGitHub, "https://github.com", "", false},
		{"gitlab", gitconnector.ProviderGitLab, "https://gitlab.com", "https://gitlab.com", true},
		{"gitlab-default-port", gitconnector.ProviderGitLab, "https://gitlab.com:443", "https://gitlab.com", true},
		{"gitlab-subpath", gitconnector.ProviderGitLab, "https://git.example/gitlab/", "https://git.example/gitlab", true},
		{"gitlab-wrong-provider", gitconnector.ProviderGitLab, "https://gitlab.com", "https://github.com/login/oauth", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			connector := gitconnector.Connector{Provider: tc.provider, BaseURL: tc.baseURL}
			if got := gitconnector.OAuthIssuerValid(connector, &tc.issuer); got != tc.valid {
				t.Fatalf("issuer accepted=%v, want %v", got, tc.valid)
			}
			if !gitconnector.OAuthIssuerValid(connector, nil) {
				t.Fatal("legacy response without issuer must remain supported")
			}
		})
	}
}

func TestOAuthCallbackRejectsIssuerBeforeTokenExchange(t *testing.T) {
	var exchanges atomic.Int32
	remote := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		exchanges.Add(1)
		_, _ = w.Write([]byte(`{"access_token":"secret","token_type":"bearer"}`))
	}))
	defer remote.Close()
	keys, err := llmgateway.NewAESKeyProvider("test", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	for _, provider := range []gitconnector.Provider{gitconnector.ProviderGitHub, gitconnector.ProviderGitLab} {
		r := gitconnector.NewService(gitconnectortest.NewMemoryRepository(), keys, gitconnector.WithHTTPClient(remote.Client()), gitconnector.WithOAuthSettings(gitconnector.OAuthSettings{RedirectURI: "https://console.example/callback"}))
		admin := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}})
		member := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "member"})
		if err := r.Bootstrap(admin, gitconnector.Connector{ID: "git", Name: "Git", Provider: provider, BaseURL: remote.URL, Enabled: true}); err != nil {
			t.Fatal(err)
		}
		secret := "app-secret"
		if _, err := r.SaveOAuthConfig(admin, gitconnector.SaveOAuthConfigRequest{ConnectorID: "git", ClientID: "app", ClientSecret: &secret}); err != nil {
			t.Fatal(err)
		}
		for _, issuer := range []string{"", "https://other.example", remote.URL + "/wrong"} {
			auth, err := r.BeginAuthorization(member, "git", "/settings")
			if err != nil {
				t.Fatal(err)
			}
			target, _ := url.Parse(auth.AuthorizationURL)
			state := target.Query().Get("state")
			out, err := r.FinishAuthorizationCallback(member, state, "code", &issuer)
			if !errors.Is(err, gitconnector.ErrOAuthAuthorization) || out.ReturnTo != "/settings" || out.ConnectorID != "git" || exchanges.Load() != 0 {
				t.Fatalf("invalid issuer must fail before exchange: %#v %v", out, err)
			}
			if _, err := r.FinishAuthorizationCallback(member, state, "code", nil); !errors.Is(err, gitconnector.ErrOAuthAuthorization) {
				t.Fatal("rejected callback state was reusable")
			}
		}
		statuses, err := r.StatusCurrent(member, "git")
		if err != nil || len(statuses) != 1 || statuses[0].Configured {
			t.Fatal("rejected issuer must not save a credential")
		}
	}
}
