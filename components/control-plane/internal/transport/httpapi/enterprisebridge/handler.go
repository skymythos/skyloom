package enterprisebridge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// Handler 处理企业连接器登录、回调、扫码挑战与身份绑定 HTTP 接口。
type Handler struct {
	Service         enterpriseconnector.Service
	Identity        *identity.Service
	LoginChallenges enterpriseconnector.LoginChallengeService
	OnContentGrant  func(enterpriseconnector.ContentConnection)
}

type organizationsResponse struct {
	Organizations []identity.Organization `json:"organizations"`
}

type providersResponse struct {
	Providers []enterpriseconnector.ProviderStatus `json:"providers"`
}

type loginChallengeReturnResponse struct {
	ReturnTo string `json:"returnTo"`
}

type loginChallengeCreateBody struct {
	BrowserNonce   string `json:"browserNonce"`
	OrganizationID string `json:"organizationId"`
	Provider       string `json:"provider"`
	ReturnTo       string `json:"returnTo"`
}

type loginChallengeBrowserBody struct {
	BrowserNonce string `json:"browserNonce"`
}

func (h Handler) Organizations(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if h.Identity == nil {
		_ = json.NewEncoder(w).Encode(organizationsResponse{Organizations: []identity.Organization{}})
		return
	}
	values, err := h.Identity.ListLoginOrganizations(r.Context())
	if err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	_ = json.NewEncoder(w).Encode(organizationsResponse{Organizations: values})
}

func (h Handler) Providers(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	providers := []enterpriseconnector.ProviderStatus{{ID: "lark", Name: "Lark"}, {ID: "feishu", Name: "飞书"}, {ID: "slack", Name: "Slack"}}
	if h.Service != nil {
		providers = h.Service.ListProviderStatuses(r.Context(), r.URL.Query().Get("organizationId"))
	}
	_ = json.NewEncoder(w).Encode(providersResponse{Providers: providers})
}

func (h Handler) BeginLogin(w http.ResponseWriter, r *http.Request) {
	if h.Service == nil {
		redirectConnectorLoginError(w, r, enterpriseconnector.ErrProviderUnavailable)
		return
	}
	returnTo := strings.TrimSpace(r.URL.Query().Get("returnTo"))
	provider := strings.TrimSpace(r.PathValue("provider"))
	if provider == "" {
		provider = "lark"
	}
	redirect, err := h.Service.BeginLogin(r.Context(), enterpriseconnector.BeginLoginRequest{OrganizationID: r.URL.Query().Get("organizationId"), Provider: provider, ReturnTo: returnTo})
	if err != nil {
		redirectConnectorLoginError(w, r, err)
		return
	}
	http.Redirect(w, r, redirect.URL, http.StatusFound)
}

func (h Handler) FinishAuthorization(w http.ResponseWriter, r *http.Request) {
	proof, hadIdentityLinkCookie := readIdentityLinkProofCookie(r)
	if hadIdentityLinkCookie {
		clearIdentityLinkProofCookie(w)
	}
	if h.Service == nil {
		redirectAuthorizationError(w, r, enterpriseconnector.ErrProviderUnavailable, "", hadIdentityLinkCookie)
		return
	}
	callback := callbackFromRequest(r)
	callback.BrowserProof = proof
	if h.tryChallengeAuthorize(w, r, callback) {
		return
	}
	outcome, err := h.Service.FinishAuthorization(r.Context(), callback)
	if err != nil {
		redirectAuthorizationError(w, r, err, outcome.Purpose, hadIdentityLinkCookie)
		return
	}
	h.completeAuthorizationOutcome(w, r, outcome, hadIdentityLinkCookie)
}

func (h Handler) tryChallengeAuthorize(w http.ResponseWriter, r *http.Request, callback enterpriseconnector.OAuthCallback) bool {
	if h.LoginChallenges == nil {
		return false
	}
	_, challengeErr := h.LoginChallenges.Authorize(r.Context(), enterpriseconnector.LoginChallengeAuthorizeRequest{Callback: callback})
	if challengeErr == nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<!doctype html><html lang=\"zh-CN\"><meta charset=\"utf-8\"><title>扫码登录成功</title><body><main><h1>授权成功</h1><p>请返回原浏览器继续。</p></main></body></html>"))
		return true
	}
	if !errors.Is(challengeErr, enterpriseconnector.ErrNotFound) {
		redirectConnectorLoginError(w, r, challengeErr)
		return true
	}
	return false
}

func (h Handler) completeAuthorizationOutcome(w http.ResponseWriter, r *http.Request, outcome enterpriseconnector.AuthorizationOutcome, hadIdentityLinkCookie bool) {
	location := outcome.Login.ReturnTo
	switch outcome.Purpose {
	case enterpriseconnector.PurposeLogin:
		identity.SetBrowserSession(w, r, identity.LoginResult{Token: outcome.Login.SessionToken, ExpiresAt: outcome.Login.ExpiresAt})
		if location == "" {
			location = "/"
		}
	case enterpriseconnector.PurposeContentGrant:
		if h.OnContentGrant != nil {
			h.OnContentGrant(outcome.Connection)
		}
		location = outcome.Connection.ReturnTo
		if location == "" {
			location = "/w/" + outcome.Connection.WorkspaceID + "/connectors"
		}
	case enterpriseconnector.PurposeIdentityLink:
		clearIdentityLinkProofCookie(w)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		http.Redirect(w, r, "/account/profile?identityLink=linked#login-methods", http.StatusSeeOther)
		return
	default:
		redirectAuthorizationError(w, r, enterpriseconnector.ErrAuthorization, outcome.Purpose, hadIdentityLinkCookie)
		return
	}
	http.Redirect(w, r, location, http.StatusFound)
}

func (h Handler) CreateLoginChallenge(w http.ResponseWriter, r *http.Request) {
	if h.LoginChallenges == nil {
		http.NotFound(w, r)
		return
	}
	var body loginChallengeCreateBody
	if err := decodeConnectorJSON(w, r, &body); err != nil {
		writeConnectorHTTPError(w, enterpriseconnector.ErrInvalid)
		return
	}
	created, err := h.LoginChallenges.Create(r.Context(), enterpriseconnector.LoginChallengeCreateRequest{BrowserNonce: body.BrowserNonce, OrganizationID: body.OrganizationID, Provider: body.Provider, ReturnTo: body.ReturnTo})
	if err != nil {
		writeConnectorHTTPError(w, err)
		return
	}
	writeConnectorJSON(w, http.StatusCreated, created)
}

func (h Handler) LoginChallengeStatus(w http.ResponseWriter, r *http.Request) {
	h.withLoginChallengeBrowser(w, r, h.LoginChallenges.Status)
}

func (h Handler) CompleteLoginChallenge(w http.ResponseWriter, r *http.Request) {
	if h.LoginChallenges == nil {
		http.NotFound(w, r)
		return
	}
	var body loginChallengeBrowserBody
	if err := decodeConnectorJSON(w, r, &body); err != nil {
		writeConnectorHTTPError(w, enterpriseconnector.ErrInvalid)
		return
	}
	outcome, err := h.LoginChallenges.Complete(r.Context(), enterpriseconnector.LoginChallengeBrowserRequest{ID: r.PathValue("challengeId"), BrowserNonce: body.BrowserNonce})
	if err != nil {
		writeConnectorHTTPError(w, err)
		return
	}
	identity.SetBrowserSession(w, r, identity.LoginResult{Token: outcome.SessionToken, ExpiresAt: outcome.ExpiresAt})
	location := outcome.ReturnTo
	if location == "" {
		location = "/"
	}
	writeConnectorJSON(w, http.StatusOK, loginChallengeReturnResponse{ReturnTo: location})
}

func (h Handler) CancelLoginChallenge(w http.ResponseWriter, r *http.Request) {
	h.withLoginChallengeBrowser(w, r, h.LoginChallenges.Cancel)
}

func (h Handler) withLoginChallengeBrowser(w http.ResponseWriter, r *http.Request, operation func(context.Context, enterpriseconnector.LoginChallengeBrowserRequest) (enterpriseconnector.LoginChallengeStatus, error)) {
	if h.LoginChallenges == nil {
		http.NotFound(w, r)
		return
	}
	var body loginChallengeBrowserBody
	if err := decodeConnectorJSON(w, r, &body); err != nil {
		writeConnectorHTTPError(w, enterpriseconnector.ErrInvalid)
		return
	}
	result, err := operation(r.Context(), enterpriseconnector.LoginChallengeBrowserRequest{ID: r.PathValue("challengeId"), BrowserNonce: body.BrowserNonce})
	if err != nil {
		writeConnectorHTTPError(w, err)
		return
	}
	writeConnectorJSON(w, http.StatusOK, result)
}

func callbackFromRequest(r *http.Request) enterpriseconnector.OAuthCallback {
	code := r.URL.Query().Get("code")
	if code == "" {
		// 钉钉 OAuth2 浏览器重定向回调参数名为 authCode。
		code = r.URL.Query().Get("authCode")
	}
	return enterpriseconnector.OAuthCallback{Provider: r.PathValue("provider"), State: r.URL.Query().Get("state"), Code: code, Error: r.URL.Query().Get("error")}
}

func writeConnectorHTTPError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	message := http.StatusText(status)
	if errors.Is(err, enterpriseconnector.ErrProviderUnavailable) {
		status = http.StatusBadGateway
		message = http.StatusText(status)
	}
	if errors.Is(err, identity.ErrAuthenticationFailed) || errors.Is(err, enterpriseconnector.ErrAuthorization) {
		status = http.StatusUnauthorized
		message = http.StatusText(status)
	}
	switch {
	case errors.Is(err, identity.ErrExternalProfileIncomplete):
		message = "企业/飞书账号未返回有效邮箱或姓名，请先在飞书/企业账号中绑定有效邮箱，并确认管理员已为自建应用开通读取用户邮箱权限后重试。"
	case errors.Is(err, identity.ErrExternalIdentityLinkRequired):
		message = "该企业身份尚未绑定，且邮箱已属于现有平台账号。请先使用原平台账号登录后前往「个人设置 → 登录方式」完成绑定；系统不会按邮箱自动合并账号。"
	case errors.Is(err, identity.ErrExternalIdentityNotBound):
		message = "该企业身份尚未绑定平台账号，且当前策略仅允许已绑定身份登录。已有账号请先使用邮箱密码登录后前往「个人设置 → 登录方式」绑定；若尚未拥有账号，请联系管理员。"
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, message, status)
}

func decodeConnectorJSON(w http.ResponseWriter, r *http.Request, target any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

func writeConnectorJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
