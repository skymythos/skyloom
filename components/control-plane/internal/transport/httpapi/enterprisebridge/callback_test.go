package enterprisebridge

import (
	"net/http"
	"net/http/httptest"
	"testing"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
)

func TestUnifiedMemberCallbackNeverSetsLoginCookie(t *testing.T) {
	t.Parallel()
	for _, provider := range []string{"lark", "feishu", "slack"} {
		for _, returnTo := range []string{"", "/w/w1/knowledge"} {
			t.Run(provider+returnTo, func(t *testing.T) {
				service := &stubEnterpriseService{outcome: &enterpriseconnector.AuthorizationOutcome{
					Purpose:    enterpriseconnector.PurposeContentGrant,
					Connection: enterpriseconnector.ContentConnection{ID: "connection-1", WorkspaceID: "w1", ReturnTo: returnTo},
				}}
				handler := Handler{Service: service, LoginChallenges: &stubLoginChallenges{authorizeErr: enterpriseconnector.ErrNotFound}}
				mux := http.NewServeMux()
				mux.HandleFunc("GET /auth/enterprise/{provider}/callback", handler.FinishAuthorization)
				request := httptest.NewRequest(http.MethodGet, "/auth/enterprise/"+provider+"/callback?state=member-state&code=member-code&purpose=login", nil)
				response := httptest.NewRecorder()
				mux.ServeHTTP(response, request)
				want := returnTo
				if want == "" {
					want = "/w/w1/connectors"
				}
				if response.Code != http.StatusFound || response.Header().Get("Location") != want || response.Header().Get("Set-Cookie") != "" {
					t.Fatalf("code=%d location=%q cookie=%q", response.Code, response.Header().Get("Location"), response.Header().Get("Set-Cookie"))
				}
				if service.callback.Provider != provider || service.callback.State != "member-state" || service.callback.Code != "member-code" {
					t.Fatalf("callback=%+v", service.callback)
				}
			})
		}
	}
}

func TestUnifiedCallbackRejectsFailureWithoutSession(t *testing.T) {
	t.Parallel()
	for _, challengeFailure := range []bool{false, true} {
		t.Run(map[bool]string{false: "authorization", true: "login-challenge"}[challengeFailure], func(t *testing.T) {
			service := &stubEnterpriseService{finishErr: enterpriseconnector.ErrAuthorization}
			challenges := &stubLoginChallenges{authorizeErr: enterpriseconnector.ErrNotFound}
			if challengeFailure {
				challenges.authorizeErr = enterpriseconnector.ErrAuthorization
			}
			handler := Handler{Service: service, LoginChallenges: challenges}
			response := httptest.NewRecorder()
			handler.FinishAuthorization(response, httptest.NewRequest(http.MethodGet, "/auth/enterprise/feishu/callback?state=invalid&code=code", nil))
			if response.Code != http.StatusSeeOther || response.Header().Get("Set-Cookie") != "" || response.Header().Get("Location") != "/login?error=login_failed" || service.finishCalled == challengeFailure {
				t.Fatalf("code=%d cookie=%q location=%q finish=%t", response.Code, response.Header().Get("Set-Cookie"), response.Header().Get("Location"), service.finishCalled)
			}
		})
	}
}
