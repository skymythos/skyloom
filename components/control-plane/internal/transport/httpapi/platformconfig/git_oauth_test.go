package platformconfighttp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	gitconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/gitconnectortest"
)

func oauthHTTPFixture(t *testing.T, provider gitconnector.Provider) (*Handler, *gitconnector.Registry, iam.Principal, iam.Principal) {
	t.Helper()
	remote := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.ParseForm() != nil || r.Form.Get("code_verifier") == "" || r.Form.Get("client_id") != "app" || r.Form.Get("client_secret") != "app-secret" {
			t.Error("invalid OAuth token exchange")
			http.Error(w, "invalid exchange", http.StatusBadRequest)
			return
		}
		if r.URL.Path != "/oauth/token" && r.URL.Path != "/login/oauth/access_token" {
			t.Error("incorrect OAuth provider endpoint")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"provider-access-secret","token_type":"bearer","refresh_token":"provider-refresh-secret","expires_in":7200}`))
	}))
	t.Cleanup(remote.Close)
	keys, err := llmgateway.NewAESKeyProvider("test", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	registry := gitconnector.NewService(gitconnectortest.NewMemoryRepository(), keys, gitconnector.WithHTTPClient(remote.Client()), gitconnector.WithOAuthSettings(gitconnector.OAuthSettings{RedirectURI: "https://fusion.example" + GitOAuthCallbackPath}))
	if err = registry.Bootstrap(t.Context(), gitconnector.Connector{ID: "git", Name: "Git", Provider: provider, BaseURL: remote.URL, APIBaseURL: remote.URL, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	owner := iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"w"}}
	admin := iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}}
	handler := New(Config{GitConnectors: registry})
	return handler, registry, owner, admin
}

func configureOAuthHTTP(t *testing.T, handler *Handler, admin iam.Principal) {
	t.Helper()
	result := serve(handler, http.MethodPost, "/api/v1/git-connector/oauth-config-save", `{"connectorId":"git","clientId":"app","clientSecret":"app-secret","expectedRevision":0}`, admin, "configure")
	assertEnvelope(t, result, http.StatusOK, "ok")
	if strings.Contains(result.Body.String(), "app-secret") {
		t.Fatal("configuration response exposed client secret")
	}
}

func beginOAuthHTTP(t *testing.T, handler *Handler, owner iam.Principal) string {
	t.Helper()
	result := serve(handler, http.MethodPost, "/api/v1/git-connector/oauth-begin", `{"connectorId":"git","returnTo":"/w/w/connectors?connector=git%3Agit&authorizationReturn=1"}`, owner, "begin")
	assertEnvelope(t, result, http.StatusOK, "ok")
	var envelope struct {
		Data gitconnector.OAuthAuthorization
	}
	if err := json.Unmarshal(result.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	redirect, err := url.Parse(envelope.Data.AuthorizationURL)
	if err != nil || redirect.Query().Get("state") == "" || redirect.Query().Get("code_challenge_method") != "S256" || redirect.Query().Get("code_challenge") == "" {
		t.Fatal("authorization URL did not contain state and PKCE")
	}
	return redirect.Query().Get("state")
}

func callbackOAuthHTTP(handler *Handler, principal iam.Principal, query string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, GitOAuthCallbackPath+query, nil)
	request = request.WithContext(iam.WithPrincipal(request.Context(), principal))
	result := httptest.NewRecorder()
	handler.GitOAuthCallback(result, request)
	return result
}

func TestGitOAuthHTTPRoundTripExposesSkybotCloneAndAgentCredentials(t *testing.T) {
	for _, provider := range []gitconnector.Provider{gitconnector.ProviderGitHub, gitconnector.ProviderGitLab} {
		t.Run(string(provider), func(t *testing.T) {
			handler, registry, owner, admin := oauthHTTPFixture(t, provider)
			var authorized []gitconnector.OAuthOutcome
			handler.config.OnGitOAuthAuthorized = func(out gitconnector.OAuthOutcome) {
				authorized = append(authorized, out)
			}
			configureOAuthHTTP(t, handler, admin)
			state := beginOAuthHTTP(t, handler, owner)
			query := "?state=" + url.QueryEscape(state) + "&code=approved"
			assertEnvelope(t, callbackOAuthHTTP(handler, iam.Principal{}, query), http.StatusUnauthorized, "auth.unauthenticated")
			assertEnvelope(t, callbackOAuthHTTP(handler, admin, query), http.StatusUnauthorized, "git_connector.oauth_authorization_invalid")
			result := callbackOAuthHTTP(handler, owner, query)
			location, err := url.Parse(result.Header().Get("Location"))
			if err != nil || result.Code != http.StatusFound || location.Path != "/w/w/connectors" || location.Query().Get("gitAuthorization") != "ok" || location.Query().Get("connector") != "git:git" {
				t.Fatalf("callback did not return to the original connector: status=%d", result.Code)
			}
			if len(authorized) != 1 || authorized[0].UserID != owner.SubjectID || authorized[0].ConnectorID != "git" || authorized[0].CredentialRevision != 1 {
				t.Fatalf("OnGitOAuthAuthorized = %+v", authorized)
			}
			assertOAuthCredentials(t, registry, owner, provider)
			assertEnvelope(t, callbackOAuthHTTP(handler, owner, query), http.StatusUnauthorized, "git_connector.oauth_authorization_invalid")
			status := serve(handler, http.MethodGet, "/api/v1/user-git-credential/status", "", owner, "")
			assertEnvelope(t, status, http.StatusOK, "ok")
			if strings.Contains(status.Body.String(), "provider-access-secret") || strings.Contains(status.Body.String(), "provider-refresh-secret") || !strings.Contains(status.Body.String(), `"authorizationType":"oauth"`) {
				t.Fatal("credential status did not provide a safe OAuth projection")
			}
		})
	}
}

func assertOAuthCredentials(t *testing.T, registry *gitconnector.Registry, owner iam.Principal, provider gitconnector.Provider) {
	t.Helper()
	credentials, err := registry.ResolveForAgent(t.Context(), owner.SubjectID)
	if err != nil || len(credentials) != 1 || credentials[0].Token != "provider-access-secret" {
		t.Fatalf("Agent could not resolve the OAuth grant: %v", err)
	}
	resolved, err := registry.ResolveForClone(t.Context(), owner.SubjectID, credentials[0].ScopeURL+"/team/repo.git", "git")
	if err != nil || resolved.Secret != "provider-access-secret" || resolved.Provider != provider {
		t.Fatalf("Skybot could not resolve the clone OAuth grant: %v", err)
	}
}

func TestGitOAuthHTTPConfigurationAndInputBoundaries(t *testing.T) {
	handler, _, owner, admin := oauthHTTPFixture(t, gitconnector.ProviderGitHub)
	path := "/api/v1/git-connector/oauth-config?connectorId=git"
	assertEnvelope(t, serve(handler, http.MethodGet, path, "", owner, ""), http.StatusForbidden, "auth.forbidden")
	assertEnvelope(t, serve(handler, http.MethodGet, path+"&extra=x", "", admin, ""), http.StatusBadRequest, "http.invalid_request")
	assertEnvelope(t, serve(handler, http.MethodGet, path, "", admin, ""), http.StatusOK, "ok")
	assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/git-connector/oauth-config?connectorId=new", "", admin, ""), http.StatusOK, "ok")
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/git-connector/oauth-config-save", `{}`, admin, ""), http.StatusBadRequest, "request.idempotency_key_required")
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/git-connector/oauth-config-save", `{"unexpected":true}`, admin, "save"), http.StatusBadRequest, "http.invalid_request")
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/git-connector/oauth-begin", `{"unexpected":true}`, owner, "begin"), http.StatusBadRequest, "http.invalid_request")
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/user-git-credential/set", `{"connectorId":"git","token":"manual"}`, owner, "set"), http.StatusNotFound, "request.not_found")
	assertEnvelope(t, serve(New(Config{}), http.MethodGet, path, "", admin, ""), http.StatusServiceUnavailable, "git_connector.unavailable")
	assertEnvelope(t, callbackOAuthHTTP(New(Config{}), owner, "?state=invalid"), http.StatusServiceUnavailable, "git_connector.unavailable")
}

func TestGitOAuthHTTPCancellationAndMalformedCallbacks(t *testing.T) {
	handler, _, owner, admin := oauthHTTPFixture(t, gitconnector.ProviderGitLab)
	configureOAuthHTTP(t, handler, admin)
	state := beginOAuthHTTP(t, handler, owner)
	result := callbackOAuthHTTP(handler, owner, "?state="+state+"&code=unused&error=access_denied")
	if result.Code != http.StatusFound || !strings.Contains(result.Header().Get("Location"), "gitAuthorization=error") || result.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("cancellation did not safely return to the initiating page")
	}
	for _, query := range []string{"", "?state=a&state=b", "?state=a&code=b&unknown=c", "?state=a&iss=x&iss=y"} {
		assertEnvelope(t, callbackOAuthHTTP(handler, owner, query), http.StatusBadRequest, "http.invalid_request")
	}
	for _, target := range []string{"", "//other.example/path", "https://other.example/path", "/%2Fother.example", "/%5Cother.example"} {
		if _, err := gitOAuthReturnURL(target, "git", true); err == nil {
			t.Errorf("unsafe callback destination was accepted: %q", target)
		}
	}
}

func TestGitOAuthBrowserCallbackAuthenticatesOnlyAfterSameOriginLanding(t *testing.T) {
	handler, registry, owner, admin := oauthHTTPFixture(t, gitconnector.ProviderGitHub)
	configureOAuthHTTP(t, handler, admin)
	state := beginOAuthHTTP(t, handler, owner)
	authenticated := false
	wrapped := handler.GitOAuthBrowserCallback(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authenticated = true
			next.ServeHTTP(w, r.WithContext(iam.WithPrincipal(r.Context(), owner)))
		})
	})
	connectors, err := registry.ListAvailable(iam.WithPrincipal(t.Context(), owner))
	if err != nil || len(connectors) != 1 {
		t.Fatal("missing OAuth connector")
	}
	query := "?state=" + state + "&code=approved&iss=" + url.QueryEscape(connectors[0].BaseURL+"/login/oauth")
	landing := httptest.NewRecorder()
	wrapped.ServeHTTP(landing, httptest.NewRequest(http.MethodGet, GitOAuthCallbackPath+query, nil))
	assertGitOAuthLandingDocument(t, landing, authenticated, state)
	completed := httptest.NewRecorder()
	wrapped.ServeHTTP(completed, httptest.NewRequest(http.MethodGet, GitOAuthCallbackPath+query+"&complete=1", nil))
	if completed.Code != http.StatusFound || !authenticated || !strings.Contains(completed.Header().Get("Location"), "gitAuthorization=ok") {
		t.Fatal("same-origin continuation must authenticate and finish authorization")
	}
	for _, query := range []string{"?state=a&complete=unexpected", "?state=a&complete=1&complete=1", "?state=a&iss=x&iss=y", "?state=a&unknown=x", "?code=missing-state", "?state=" + strings.Repeat("s", 17000)} {
		result := httptest.NewRecorder()
		wrapped.ServeHTTP(result, httptest.NewRequest(http.MethodGet, GitOAuthCallbackPath+query, nil))
		assertEnvelope(t, result, http.StatusBadRequest, "http.invalid_request")
	}
}

func assertGitOAuthLandingDocument(t *testing.T, landing *httptest.ResponseRecorder, authenticated bool, state string) {
	t.Helper()
	body := landing.Body.String()
	csp := landing.Header().Get("Content-Security-Policy")
	if landing.Code != http.StatusOK || authenticated || !strings.Contains(body, gitOAuthContinueScript) || strings.Contains(body, state) {
		t.Fatal("initial cross-site callback must serve a static same-origin document without consuming the grant")
	}
	styleHash := "style-src 'sha256-" + cspSHA256(extractInlineBlock(body, "<style>", "</style>")) + "'"
	scriptHash := "script-src 'sha256-" + cspSHA256(extractInlineBlock(body, "<script>", "</script>")) + "'"
	if strings.Contains(csp, "unsafe-inline") || !strings.Contains(csp, styleHash) || !strings.Contains(csp, scriptHash) {
		t.Fatalf("landing CSP must pin exact SHA-256 hashes for inline style and script: %s", csp)
	}
	for _, snippet := range []string{`<meta name="color-scheme" content="light dark"`, `<main class="page-main">`, `<progress id="handoff-spinner"`, "SkyMythos.ai", "正在完成授权", "Completing authorization", "<noscript>"} {
		if !strings.Contains(body, snippet) {
			t.Fatalf("landing HTML missing required structure %q", snippet)
		}
	}
}
