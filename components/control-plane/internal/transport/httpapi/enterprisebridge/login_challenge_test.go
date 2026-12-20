package enterprisebridge

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type stubLoginChallenges struct {
	authorizeErr error
	completed    enterpriseconnector.LoginOutcome
}

func (s *stubLoginChallenges) Create(context.Context, enterpriseconnector.LoginChallengeCreateRequest) (enterpriseconnector.LoginChallengeCreated, error) {
	return enterpriseconnector.LoginChallengeCreated{ID: "challenge-1", AuthorizationURL: "https://open.feishu.cn/authorize", ExpiresAt: time.Now().Add(time.Minute)}, nil
}
func (s *stubLoginChallenges) Authorize(context.Context, enterpriseconnector.LoginChallengeAuthorizeRequest) (enterpriseconnector.LoginChallengeStatus, error) {
	return enterpriseconnector.LoginChallengeStatus{ID: "challenge-1", State: enterpriseconnector.LoginChallengeAuthorized}, s.authorizeErr
}
func (s *stubLoginChallenges) Status(context.Context, enterpriseconnector.LoginChallengeBrowserRequest) (enterpriseconnector.LoginChallengeStatus, error) {
	return enterpriseconnector.LoginChallengeStatus{ID: "challenge-1", State: enterpriseconnector.LoginChallengePending}, nil
}
func (s *stubLoginChallenges) Complete(context.Context, enterpriseconnector.LoginChallengeBrowserRequest) (enterpriseconnector.LoginOutcome, error) {
	return s.completed, nil
}
func (s *stubLoginChallenges) Cancel(context.Context, enterpriseconnector.LoginChallengeBrowserRequest) (enterpriseconnector.LoginChallengeStatus, error) {
	return enterpriseconnector.LoginChallengeStatus{ID: "challenge-1", State: enterpriseconnector.LoginChallengeCanceled}, nil
}

type stubEnterpriseService struct {
	enterpriseconnector.Service
	finishCalled bool
	outcome      *enterpriseconnector.AuthorizationOutcome
	callback     enterpriseconnector.OAuthCallback
	finishErr    error
}

func (s *stubEnterpriseService) FinishAuthorization(_ context.Context, callback enterpriseconnector.OAuthCallback) (enterpriseconnector.AuthorizationOutcome, error) {
	s.finishCalled = true
	s.callback = callback
	if s.outcome != nil {
		return *s.outcome, s.finishErr
	}
	return enterpriseconnector.AuthorizationOutcome{Purpose: enterpriseconnector.PurposeLogin, Login: enterpriseconnector.LoginOutcome{SessionToken: "ordinary", ExpiresAt: time.Now().Add(time.Hour), ReturnTo: "/ordinary"}}, s.finishErr
}

func TestLoginChallengeCallbackDoesNotSetSessionInScanningBrowser(t *testing.T) {
	t.Parallel()
	service := &stubEnterpriseService{}
	handler := Handler{Service: service, LoginChallenges: &stubLoginChallenges{}}
	request := httptest.NewRequest(http.MethodGet, "/auth/enterprise/feishu/callback?state=s&code=c", nil)
	response := httptest.NewRecorder()

	handler.FinishAuthorization(response, request)

	if response.Code != http.StatusOK || service.finishCalled || response.Header().Get("Set-Cookie") != "" || !strings.Contains(response.Body.String(), "授权成功") {
		t.Fatalf("code=%d finish=%v cookie=%q body=%q", response.Code, service.finishCalled, response.Header().Get("Set-Cookie"), response.Body.String())
	}
}

func TestOrdinaryLoginFallsBackWhenStateIsNotAChallenge(t *testing.T) {
	t.Parallel()
	service := &stubEnterpriseService{}
	handler := Handler{Service: service, LoginChallenges: &stubLoginChallenges{authorizeErr: enterpriseconnector.ErrNotFound}}
	request := httptest.NewRequest(http.MethodGet, "/auth/enterprise/feishu/callback?state=s&code=c", nil)
	response := httptest.NewRecorder()

	handler.FinishAuthorization(response, request)

	if response.Code != http.StatusFound || !service.finishCalled || response.Header().Get("Location") != "/ordinary" || response.Header().Get("Set-Cookie") == "" {
		t.Fatalf("code=%d finish=%v location=%q cookie=%q", response.Code, service.finishCalled, response.Header().Get("Location"), response.Header().Get("Set-Cookie"))
	}
}

func TestCompleteLoginChallengeSetsSessionOnlyAfterBrowserProof(t *testing.T) {
	t.Parallel()
	handler := Handler{LoginChallenges: &stubLoginChallenges{completed: enterpriseconnector.LoginOutcome{SessionToken: "transferred", ExpiresAt: time.Now().Add(time.Hour), ReturnTo: "/w/demo"}}}
	request := httptest.NewRequest(http.MethodPost, "/auth/enterprise/login-challenges/challenge-1/complete", strings.NewReader(`{"browserNonce":"proof"}`))
	request.SetPathValue("challengeId", "challenge-1")
	response := httptest.NewRecorder()

	handler.CompleteLoginChallenge(response, request)

	if response.Code != http.StatusOK || response.Header().Get("Set-Cookie") == "" || !strings.Contains(response.Body.String(), `"returnTo":"/w/demo"`) {
		t.Fatalf("code=%d cookie=%q body=%q", response.Code, response.Header().Get("Set-Cookie"), response.Body.String())
	}
}

func TestCreateLoginChallengeRejectsUnknownFields(t *testing.T) {
	t.Parallel()
	handler := Handler{LoginChallenges: &stubLoginChallenges{}}
	request := httptest.NewRequest(http.MethodPost, "/auth/enterprise/login-challenges", strings.NewReader(`{"browserNonce":"proof","unexpected":true}`))
	response := httptest.NewRecorder()

	handler.CreateLoginChallenge(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("code=%d body=%q", response.Code, response.Body.String())
	}
}

func TestConnectorHTTPErrorExplainsExternalLoginRequirementsWithoutSession(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name string
		err  error
		body string
	}{
		{name: "incomplete profile", err: identity.ErrExternalProfileIncomplete, body: "企业/飞书账号未返回有效邮箱或姓名，请先在飞书/企业账号中绑定有效邮箱，并确认管理员已为自建应用开通读取用户邮箱权限后重试。"},
		{name: "identity link required", err: identity.ErrExternalIdentityLinkRequired, body: "不会按邮箱自动合并账号"},
		{name: "identity not bound", err: identity.ErrExternalIdentityNotBound, body: "个人设置 → 登录方式"},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			writeConnectorHTTPError(response, test.err)

			if response.Code != http.StatusUnauthorized || response.Header().Get("Cache-Control") != "no-store" || response.Header().Get("Set-Cookie") != "" || !strings.Contains(response.Body.String(), test.body) {
				t.Fatalf("code=%d cache-control=%q cookie=%q body=%q", response.Code, response.Header().Get("Cache-Control"), response.Header().Get("Set-Cookie"), response.Body.String())
			}
			if strings.Contains(response.Body.String(), "应开通并发布") {
				t.Fatalf("missing profile must not be diagnosed as a missing permission: %q", response.Body.String())
			}
			if !errors.Is(test.err, identity.ErrAuthenticationFailed) {
				t.Fatalf("error no longer classifies as authentication failure: %v", test.err)
			}
		})
	}
}
