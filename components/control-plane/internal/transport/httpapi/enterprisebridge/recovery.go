package enterprisebridge

import (
	"errors"
	"net/http"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// redirectConnectorLoginError 将浏览器授权失败送回登录入口；地址中只携带固定分类，
// 不转发供应商错误、授权码或 state，避免刷新失败回调时重放已消费的请求。
func redirectConnectorLoginError(w http.ResponseWriter, r *http.Request, err error) {
	code := "login_failed"
	switch {
	case errors.Is(err, enterpriseconnector.ErrAuthorizationExpired):
		code = "login_expired"
	case errors.Is(err, enterpriseconnector.ErrAuthorizationDenied):
		code = "authorization_denied"
	case errors.Is(err, identity.ErrExternalProfileIncomplete):
		code = "profile_incomplete"
	case errors.Is(err, identity.ErrExternalIdentityLinkRequired):
		code = "identity_link_required"
	case errors.Is(err, identity.ErrExternalIdentityNotBound):
		code = "identity_not_bound"
	case errors.Is(err, enterpriseconnector.ErrProviderUnavailable), errors.Is(err, enterpriseconnector.ErrSecretUnavailable):
		code = "provider_unavailable"
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, "/login?error="+code, http.StatusSeeOther)
}

func redirectAuthorizationError(w http.ResponseWriter, r *http.Request, err error, purpose enterpriseconnector.Purpose, hadIdentityLinkCookie bool) {
	if purpose == enterpriseconnector.PurposeIdentityLink || hadIdentityLinkCookie {
		redirectIdentityLinkError(w, r, err)
		return
	}
	redirectConnectorLoginError(w, r, err)
}

func redirectIdentityLinkError(w http.ResponseWriter, r *http.Request, err error) {
	code := "link_failed"
	switch {
	case errors.Is(err, identity.ErrExternalIdentityAlreadyLinked):
		code = "identity_already_linked"
	case errors.Is(err, enterpriseconnector.ErrAuthorizationDenied):
		code = "authorization_denied"
	case errors.Is(err, enterpriseconnector.ErrAuthorizationExpired), errors.Is(err, enterpriseconnector.ErrNotFound):
		code = "link_expired"
	case errors.Is(err, enterpriseconnector.ErrProviderUnavailable), errors.Is(err, enterpriseconnector.ErrSecretUnavailable):
		code = "provider_unavailable"
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, "/account/profile?identityLinkError="+code+"#login-methods", http.StatusSeeOther)
}
