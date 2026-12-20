package gitconnector_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	gitconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/gitconnectortest"
)

func TestOAuthFlowAndConcurrentRefresh(t *testing.T) {
	for _, provider := range []gitconnector.Provider{gitconnector.ProviderGitHub, gitconnector.ProviderGitLab} {
		t.Run(string(provider), func(t *testing.T) {
			var refreshes atomic.Int32
			var challenge string
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if err := req.ParseForm(); err != nil {
					t.Error(err)
					w.WriteHeader(400)
					return
				}
				if req.Form.Get("client_secret") != "app-secret" {
					t.Error("client secret missing")
				}
				if req.Form.Get("grant_type") == "refresh_token" {
					refreshes.Add(1)
					if provider == gitconnector.ProviderGitLab && req.Form.Get("redirect_uri") != "https://console.example/callback" {
						t.Error("refresh redirect URI changed")
					}
					if req.Form.Get("refresh_token") != "refresh-secret" {
						t.Error("refresh token mismatch")
					}
					_, _ = fmt.Fprint(w, `{"access_token":"refreshed-secret","refresh_token":"rotated-secret","token_type":"bearer","expires_in":3600}`)
					return
				}
				h := sha256.Sum256([]byte(req.Form.Get("code_verifier")))
				if base64.RawURLEncoding.EncodeToString(h[:]) != challenge {
					t.Error("PKCE mismatch")
				}
				_, _ = fmt.Fprint(w, `{"access_token":"access-secret","refresh_token":"refresh-secret","token_type":"bearer","expires_in":10}`)
			}))
			defer server.Close()
			repo := gitconnectortest.NewMemoryRepository()
			keys, _ := llmgateway.NewAESKeyProvider("test", []byte("0123456789abcdef0123456789abcdef"))
			registry := gitconnector.NewService(repo, keys, gitconnector.WithHTTPClient(server.Client()), gitconnector.WithOAuthSettings(gitconnector.OAuthSettings{RedirectURI: "https://console.example/callback"}))
			admin := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
			member := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "user-a"})
			connector := gitconnector.Connector{ID: "company", Name: "Company", Provider: provider, BaseURL: server.URL, APIBaseURL: server.URL + "/api", Enabled: true}
			if err := registry.Bootstrap(admin, connector); err != nil {
				t.Fatal(err)
			}
			secret := "app-secret"
			if _, err := registry.SaveOAuthConfig(admin, gitconnector.SaveOAuthConfigRequest{ConnectorID: "company", ClientID: "client", ClientSecret: &secret}); err != nil {
				t.Fatal(err)
			}
			auth, err := registry.BeginAuthorization(member, "company", "/settings?tab=git")
			if err != nil {
				t.Fatal(err)
			}
			u, _ := url.Parse(auth.AuthorizationURL)
			challenge = u.Query().Get("code_challenge")
			if challenge == "" || u.Query().Get("code_challenge_method") != "S256" {
				t.Fatal("missing PKCE")
			}
			state := u.Query().Get("state")
			out, err := registry.FinishAuthorizationCallback(member, state, "code", nil)
			if err != nil || out.ReturnTo != "/settings?tab=git" {
				t.Fatalf("callback %#v %v", out, err)
			}
			if _, err = registry.FinishAuthorizationCallback(member, state, "code", nil); !errors.Is(err, gitconnector.ErrOAuthAuthorization) {
				t.Fatalf("replay %v", err)
			}
			gitconnector.OAuthSettingsPtr(registry).RedirectURI = "https://new-console.example/callback"
			var wg sync.WaitGroup
			for range 10 {
				wg.Go(func() {
					v, e := registry.ResolveForTask(context.Background(), "user-a", server.URL+"/team/repo.git", nil)
					if e != nil || v.Secret != "refreshed-secret" || v.CredentialRevision != 1 {
						t.Errorf("resolve %#v %v", v, e)
					}
				})
			}
			wg.Wait()
			if refreshes.Load() != 1 {
				t.Fatalf("refreshes %d", refreshes.Load())
			}
			agent, err := registry.ResolveForAgent(context.Background(), "user-a")
			if err != nil || len(agent) != 1 || agent[0].Token != "refreshed-secret" {
				t.Fatalf("agent %v %v", agent, err)
			}
			statuses, err := registry.StatusCurrent(member, "company")
			if err != nil || statuses[0].Revision != 1 || statuses[0].AuthorizationType != "oauth" || statuses[0].ExpiresAt == nil {
				t.Fatalf("status %v %v", statuses, err)
			}
			encoded, _ := json.Marshal(statuses)
			for _, s := range []string{"access-secret", "refresh-secret", "app-secret", "refreshed-secret"} {
				if strings.Contains(string(encoded), s) {
					t.Fatal("secret in status")
				}
			}
			if _, err = registry.DeleteCurrent(member, gitconnector.DeleteCredentialRequest{ConnectorID: "company", ExpectedRevision: 1}); err != nil {
				t.Fatal(err)
			}
			if _, err = registry.ResolveForTask(context.Background(), "user-a", server.URL+"/team/repo.git", &gitconnector.Selection{ConnectorID: "company", ConnectorRevision: 1, CredentialRevision: 1, RepositoryAuthority: u.Host + ":443"}); err == nil {
				t.Fatal("revoked credential resolved")
			}
		})
	}
}
func TestOAuthStateValidationAndCAS(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = fmt.Fprint(w, `{"access_token":"secret","token_type":"bearer"}`)
	}))
	defer server.Close()
	repo := gitconnectortest.NewMemoryRepository()
	keys, _ := llmgateway.NewAESKeyProvider("test", []byte("0123456789abcdef0123456789abcdef"))
	r := gitconnector.NewService(repo, keys, gitconnector.WithHTTPClient(server.Client()), gitconnector.WithOAuthSettings(gitconnector.OAuthSettings{RedirectURI: "https://console.example/callback"}))
	admin := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	member := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "user-a"})
	_ = r.Bootstrap(admin, gitconnector.Connector{ID: "company", Name: "Company", Provider: gitconnector.ProviderGitLab, BaseURL: server.URL, Enabled: true})
	secret := "client-secret"
	_, err := r.SaveOAuthConfig(admin, gitconnector.SaveOAuthConfigRequest{ConnectorID: "company", ClientID: "client", ClientSecret: &secret})
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"//evil", "/%2f%2fevil", "/%252f%252fevil", "/\\evil", "/ok\nlocation"} {
		if _, err = r.BeginAuthorization(member, "company", bad); !errors.Is(err, gitconnector.ErrInvalid) {
			t.Fatalf("accepted %q: %v", bad, err)
		}
	}
	if _, err = r.BeginAuthorization(member, "company", "/w/ws/connectors?connector=git%3Agithub&authorizationReturn=1"); err != nil {
		t.Fatalf("encoded query rejected: %v", err)
	}
	begin := func() string {
		a, e := r.BeginAuthorization(member, "company", "/settings")
		if e != nil {
			t.Fatal(e)
		}
		u, _ := url.Parse(a.AuthorizationURL)
		return u.Query().Get("state")
	}
	state := begin()
	other := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "user-b"})
	if _, err = r.FinishAuthorizationCallback(context.Background(), state, "code", nil); !errors.Is(err, gitconnector.ErrOAuthAuthorization) {
		t.Fatalf("anonymous callback: %v", err)
	}
	if _, err = r.FinishAuthorizationCallback(other, state, "code", nil); !errors.Is(err, gitconnector.ErrOAuthAuthorization) {
		t.Fatalf("other user callback: %v", err)
	}
	if _, err = repo.GetCredential(context.Background(), "user-a", "company", 0); !errors.Is(err, gitconnector.ErrNotFound) {
		t.Fatalf("unexpected credential: %v", err)
	}
	if out, err := r.FinishAuthorizationCallback(member, state, "", nil); !errors.Is(err, gitconnector.ErrOAuthAuthorization) || out.ReturnTo != "/settings" {
		t.Fatalf("owner could not consume state: %#v %v", out, err)
	}
	state = begin()
	if _, err = r.SetCurrent(member, gitconnector.SetCredentialRequest{ConnectorID: "company", Token: "new-token"}); err != nil {
		t.Fatal(err)
	}
	out, err := r.FinishAuthorizationCallback(member, state, "code", nil)
	if !errors.Is(err, gitconnector.ErrOAuthAuthorization) || out.ReturnTo != "/settings" {
		t.Fatalf("CAS %v %v", out, err)
	}
	state = begin()
	out, err = r.FinishAuthorizationCallback(member, state, "", nil)
	if !errors.Is(err, gitconnector.ErrOAuthAuthorization) || out.ReturnTo != "/settings" {
		t.Fatalf("cancel %v %v", out, err)
	}
	state = begin()
	gitconnector.SetNow(r, func() time.Time { return time.Now().Add(11 * time.Minute) })
	if _, err = r.FinishAuthorizationCallback(member, state, "code", nil); !errors.Is(err, gitconnector.ErrOAuthAuthorization) {
		t.Fatalf("expiry %v", err)
	}
}

func TestOAuthConfigStatusAndCallbackInvalidation(t *testing.T) {
	repo := gitconnectortest.NewMemoryRepository()
	keys, _ := llmgateway.NewAESKeyProvider("test", []byte("0123456789abcdef0123456789abcdef"))
	r := gitconnector.NewService(repo, keys)
	admin := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	member := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "user-a"})
	status, err := r.OAuthConfigStatus(admin, "future")
	if err != nil || status.ConnectorID != "future" || status.RedirectURI != "" {
		t.Fatalf("empty config %#v %v", status, err)
	}
	_ = r.Bootstrap(admin, gitconnector.Connector{ID: "future", Name: "Future", Provider: gitconnector.ProviderGitHub, BaseURL: "https://github.com", Enabled: true})
	secret := "client-secret"
	status, err = r.SaveOAuthConfig(admin, gitconnector.SaveOAuthConfigRequest{ConnectorID: "future", ClientID: "client", ClientSecret: &secret})
	if err != nil || status.Revision != 1 {
		t.Fatalf("save %#v %v", status, err)
	}
	if _, err = r.BeginAuthorization(member, "future", "/settings"); !errors.Is(err, gitconnector.ErrSecretUnavailable) {
		t.Fatalf("missing callback: %v", err)
	}
	gitconnector.OAuthSettingsPtr(r).RedirectURI = "https://console.example/callback"
	a, err := r.BeginAuthorization(member, "future", "/settings")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(a.AuthorizationURL)
	if _, err = r.SaveOAuthConfig(admin, gitconnector.SaveOAuthConfigRequest{ConnectorID: "future", ClientID: "other", ExpectedRevision: 1}); !errors.Is(err, gitconnector.ErrInvalid) {
		t.Fatalf("changed client without secret: %v", err)
	}
	_, err = r.SaveOAuthConfig(admin, gitconnector.SaveOAuthConfigRequest{ConnectorID: "future", ClientID: "client", ExpectedRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.FinishAuthorizationCallback(member, u.Query().Get("state"), "code", nil)
	if !errors.Is(err, gitconnector.ErrOAuthAuthorization) || out.ReturnTo != "/settings" {
		t.Fatalf("changed config %#v %v", out, err)
	}
}

func TestOAuthTokenResponseFailureDoesNotLeakOrFollowRedirect(t *testing.T) {
	var targetCalls atomic.Int32
	target := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { targetCalls.Add(1) }))
	defer target.Close()
	provider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		http.Redirect(w, req, target.URL, http.StatusTemporaryRedirect)
	}))
	defer provider.Close()
	keys, _ := llmgateway.NewAESKeyProvider("test", []byte("0123456789abcdef0123456789abcdef"))
	r := gitconnector.NewService(gitconnectortest.NewMemoryRepository(), keys, gitconnector.WithHTTPClient(provider.Client()))
	_, err := gitconnector.ExchangeOAuth(context.Background(), r, gitconnector.Connector{Provider: gitconnector.ProviderGitHub, BaseURL: provider.URL}, gitconnector.OAuthConfigRecord{ClientID: "id"}, "private-client-secret", url.Values{"code": {"private-code"}})
	if !errors.Is(err, gitconnector.ErrOAuthAuthorization) || strings.Contains(err.Error(), "private-") || targetCalls.Load() != 0 {
		t.Fatalf("redirect error %v, target calls %d", err, targetCalls.Load())
	}
}

func TestOAuthFrozenRevisionSurvivesReauthorizationButNotRevocation(t *testing.T) {
	var authCount atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_ = req.ParseForm()
		if req.Form.Get("grant_type") == "refresh_token" {
			_, _ = fmt.Fprint(w, `{"access_token":"old-refreshed","refresh_token":"rotated","token_type":"bearer","expires_in":3600}`)
			return
		}
		n := authCount.Add(1)
		_, _ = fmt.Fprintf(w, `{"access_token":"token-%d","refresh_token":"refresh-%d","token_type":"bearer","expires_in":10}`, n, n)
	}))
	defer server.Close()
	repo := gitconnectortest.NewMemoryRepository()
	keys, _ := llmgateway.NewAESKeyProvider("test", []byte("0123456789abcdef0123456789abcdef"))
	r := gitconnector.NewService(repo, keys, gitconnector.WithHTTPClient(server.Client()), gitconnector.WithOAuthSettings(gitconnector.OAuthSettings{RedirectURI: "https://console.example/callback"}))
	admin := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	member := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "user-a"})
	_ = r.Bootstrap(admin, gitconnector.Connector{ID: "company", Name: "Company", Provider: gitconnector.ProviderGitLab, BaseURL: server.URL, Enabled: true})
	secret := "secret"
	if _, err := r.SaveOAuthConfig(admin, gitconnector.SaveOAuthConfigRequest{ConnectorID: "company", ClientID: "client", ClientSecret: &secret}); err != nil {
		t.Fatal(err)
	}
	authorize := func() {
		t.Helper()
		a, err := r.BeginAuthorization(member, "company", "/settings")
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(a.AuthorizationURL)
		if _, err = r.FinishAuthorizationCallback(member, u.Query().Get("state"), "code", nil); err != nil {
			t.Fatal(err)
		}
	}
	authorize()
	u, _ := url.Parse(server.URL)
	selection := gitconnector.Selection{ConnectorID: "company", ConnectorRevision: 1, CredentialRevision: 1, Provider: gitconnector.ProviderGitLab, RepositoryAuthority: gitconnector.CanonicalAuthority(u)}
	authorize()
	old, err := r.ResolveForTask(context.Background(), "user-a", server.URL+"/team/repo.git", &selection)
	if err != nil || old.Secret != "old-refreshed" || old.CredentialRevision != 1 {
		t.Fatalf("old frozen token: %#v %v", old, err)
	}
	if _, err = r.DeleteCurrent(member, gitconnector.DeleteCredentialRequest{ConnectorID: "company", ExpectedRevision: 2}); err != nil {
		t.Fatal(err)
	}
	authorize()
	if _, err = r.ResolveForTask(context.Background(), "user-a", server.URL+"/team/repo.git", &selection); !errors.Is(err, gitconnector.ErrSecretUnavailable) {
		t.Fatalf("revoked frozen token: %v", err)
	}
}
