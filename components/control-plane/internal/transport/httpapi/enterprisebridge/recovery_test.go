package enterprisebridge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestEnterpriseCallbackRecoversWithSafeLoginNotice(t *testing.T) {
	t.Parallel()
	for _, provider := range []string{"feishu", "lark", "slack"} {
		for _, test := range []struct {
			name string
			err  error
			code string
		}{
			{"expired", enterpriseconnector.ErrAuthorizationExpired, "login_expired"},
			{"denied", enterpriseconnector.ErrAuthorizationDenied, "authorization_denied"},
			{"profile", identity.ErrExternalProfileIncomplete, "profile_incomplete"},
			{"binding", identity.ErrExternalIdentityLinkRequired, "identity_link_required"},
			{"not_bound", identity.ErrExternalIdentityNotBound, "identity_not_bound"},
			{"provider", enterpriseconnector.ErrProviderUnavailable, "provider_unavailable"},
			{"secret", enterpriseconnector.ErrSecretUnavailable, "provider_unavailable"},
			{"invalid", enterpriseconnector.ErrAuthorization, "login_failed"},
			{"unexpected", errors.New("private-provider-error"), "login_failed"},
		} {
			t.Run(provider+"/"+test.name, func(t *testing.T) {
				for _, challenge := range []bool{false, true} {
					service := &stubEnterpriseService{finishErr: fmt.Errorf("private-cause: %w", test.err)}
					challenges := &stubLoginChallenges{authorizeErr: enterpriseconnector.ErrNotFound}
					if challenge {
						challenges.authorizeErr = service.finishErr
					}
					handler := Handler{Service: service, LoginChallenges: challenges}
					mux := http.NewServeMux()
					mux.HandleFunc("GET /auth/enterprise/{provider}/callback", handler.FinishAuthorization)
					response := httptest.NewRecorder()
					mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/auth/enterprise/"+provider+"/callback?code=private-code&state=private-state&error_description=private-description&returnTo=https://example.invalid", nil))
					assertEnterpriseLoginRecovery(t, response, test.code)
					if service.finishCalled == challenge {
						t.Fatalf("callback retried after challenge failure: challenge=%t finish=%t", challenge, service.finishCalled)
					}
				}
			})
		}
	}
}

func assertEnterpriseLoginRecovery(t *testing.T, response *httptest.ResponseRecorder, code string) {
	t.Helper()
	location := "/login?error=" + code
	if response.Code != http.StatusSeeOther || response.Header().Get("Location") != location {
		t.Fatalf("status=%d location=%q", response.Code, response.Header().Get("Location"))
	}
	if response.Header().Get("Set-Cookie") != "" || response.Header().Get("Cache-Control") != "no-store" || response.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("unsafe recovery headers: %v", response.Header())
	}
	want := "<a href=\"" + location + "\">See Other</a>.\n\n"
	if response.Body.String() != want {
		t.Fatalf("recovery leaked callback or error details: %q", response.Body.String())
	}
}

type unavailableLoginService struct{ enterpriseconnector.Service }

func (unavailableLoginService) BeginLogin(context.Context, enterpriseconnector.BeginLoginRequest) (enterpriseconnector.AuthorizationRedirect, error) {
	return enterpriseconnector.AuthorizationRedirect{}, enterpriseconnector.ErrProviderUnavailable
}

func TestEnterpriseBrowserEntryRecoversWhenProviderUnavailable(t *testing.T) {
	t.Parallel()
	for _, service := range []enterpriseconnector.Service{nil, unavailableLoginService{}} {
		handler := Handler{Service: service}
		response := httptest.NewRecorder()
		handler.BeginLogin(response, httptest.NewRequest(http.MethodGet, "/auth/enterprise/feishu", nil))
		assertEnterpriseLoginRecovery(t, response, "provider_unavailable")
	}
	handler := Handler{}
	response := httptest.NewRecorder()
	handler.FinishAuthorization(response, httptest.NewRequest(http.MethodGet, "/auth/enterprise/feishu/callback", nil))
	assertEnterpriseLoginRecovery(t, response, "provider_unavailable")
}
