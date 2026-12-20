package platformconfighttp

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestGitOAuthBrowserIssuerRoundTrip(t *testing.T) {
	for _, provider := range []gitconnector.Provider{gitconnector.ProviderGitHub, gitconnector.ProviderGitLab} {
		for _, tc := range []struct {
			name     string
			suffix   string
			approved bool
		}{
			{"matching", "", true},
			{"legacy", "legacy", true},
			{"empty", "empty", false},
			{"wrong-issuer", "wrong", false},
			{"provider-error", "&error=access_denied", false},
		} {
			t.Run(string(provider)+"/"+tc.name, func(t *testing.T) {
				handler, registry, owner, admin := oauthHTTPFixture(t, provider)
				configureOAuthHTTP(t, handler, admin)
				state := beginOAuthHTTP(t, handler, owner)
				connectors, err := registry.ListAvailable(iam.WithPrincipal(t.Context(), owner))
				if err != nil || len(connectors) != 1 {
					t.Fatal("missing OAuth connector")
				}
				issuer := connectors[0].BaseURL
				if provider == gitconnector.ProviderGitHub {
					issuer += "/login/oauth"
				}
				query := "?state=" + state + "&code=approved" + callbackIssuerQuery(issuer, tc.suffix)
				wrapped := handler.GitOAuthBrowserCallback(func(next http.Handler) http.Handler {
					return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						next.ServeHTTP(w, r.WithContext(iam.WithPrincipal(r.Context(), owner)))
					})
				})
				landing := httptest.NewRecorder()
				wrapped.ServeHTTP(landing, httptest.NewRequest(http.MethodGet, GitOAuthCallbackPath+query, nil))
				if landing.Code != http.StatusOK {
					t.Fatalf("initial callback rejected: %d", landing.Code)
				}
				completed := httptest.NewRecorder()
				wrapped.ServeHTTP(completed, httptest.NewRequest(http.MethodGet, GitOAuthCallbackPath+query+"&complete=1", nil))
				target, err := url.Parse(completed.Header().Get("Location"))
				if err != nil || completed.Code != http.StatusFound || target.Path != "/w/w/connectors" || (target.Query().Get("gitAuthorization") == "ok") != tc.approved {
					t.Fatalf("incorrect authorization result: status=%d location=%v", completed.Code, target)
				}
			})
		}
	}
}

func callbackIssuerQuery(issuer, variant string) string {
	switch variant {
	case "legacy":
		return ""
	case "empty":
		return "&iss="
	case "wrong":
		return "&iss=" + url.QueryEscape("https://other.example/login/oauth")
	default:
		return "&iss=" + url.QueryEscape(issuer) + variant
	}
}
