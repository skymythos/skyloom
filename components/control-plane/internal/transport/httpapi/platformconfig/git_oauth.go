package platformconfighttp

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
)

// GitOAuthCallbackPath 是供应商登记的授权回调；登录身份和一次性 state 共同绑定发起用户。
const GitOAuthCallbackPath = "/api/v1/git-connector/oauth-callback"

type gitOAuthConnector interface {
	OAuthConfigStatus(context.Context, string) (gitconnector.OAuthConfigStatus, error)
	SaveOAuthConfig(context.Context, gitconnector.SaveOAuthConfigRequest) (gitconnector.OAuthConfigStatus, error)
	BeginAuthorization(context.Context, string, string) (gitconnector.OAuthAuthorization, error)
	FinishAuthorizationCallback(context.Context, string, string, *string) (gitconnector.OAuthOutcome, error)
}

func (h *Handler) gitOAuth(w http.ResponseWriter, r *http.Request, operation string) {
	admin := operation != "git-connector/oauth-begin"
	if _, ok := h.principal(w, r, admin); !ok {
		return
	}
	port, ok := h.config.GitConnectors.(gitOAuthConnector)
	if !ok {
		h.unavailable(w, r, "git_connector")
		return
	}
	switch operation {
	case "git-connector/oauth-config":
		values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "connectorId", Required: true}}})
		if err != nil {
			h.invalid(w, r)
			return
		}
		status, err := port.OAuthConfigStatus(r.Context(), values.String("connectorId"))
		h.writeGit(w, r, status, err, false)
	case "git-connector/oauth-config-save":
		var input gitconnector.SaveOAuthConfigRequest
		if !h.json(w, r, &input) {
			return
		}
		status, err := port.SaveOAuthConfig(r.Context(), input)
		h.writeGit(w, r, status, err, false)
	case "git-connector/oauth-begin":
		var input struct {
			ConnectorID string `json:"connectorId"`
			ReturnTo    string `json:"returnTo"`
		}
		if !h.json(w, r, &input) {
			return
		}
		redirect, err := port.BeginAuthorization(r.Context(), input.ConnectorID, input.ReturnTo)
		h.writeGit(w, r, redirect, err, false)
	}
}

// GitOAuthCallback 校验原登录身份并消费一次性事务，回到原站内页面。
func (h *Handler) GitOAuthCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if _, ok := h.principal(w, r, false); !ok {
		return
	}
	port, ok := h.config.GitConnectors.(gitOAuthConnector)
	if !ok {
		h.unavailable(w, r, "git_connector")
		return
	}
	values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "state", Required: true}, {Name: "code"}, {Name: "iss"}, {Name: "error"}, {Name: "error_description"}, {Name: "error_uri"}}})
	if err != nil {
		h.invalid(w, r)
		return
	}
	code := values.String("code")
	if values.String("error") != "" {
		code = ""
	}
	var issuer *string
	if r.URL.Query().Has("iss") {
		value := values.String("iss")
		issuer = &value
	}
	outcome, finishErr := port.FinishAuthorizationCallback(r.Context(), values.String("state"), code, issuer)
	if finishErr == nil && h.config.OnGitOAuthAuthorized != nil {
		h.config.OnGitOAuthAuthorized(outcome)
	}
	target, err := gitOAuthReturnURL(outcome.ReturnTo, outcome.ConnectorID, finishErr == nil)
	if err != nil {
		h.gitFailure(w, r, gitconnector.ErrOAuthAuthorization)
		return
	}
	http.Redirect(w, r, target, http.StatusFound)
}

func gitOAuthReturnURL(returnTo, connectorID string, approved bool) (string, error) {
	target, err := url.Parse(returnTo)
	if err != nil || target.Scheme != "" || target.Host != "" || !strings.HasPrefix(target.Path, "/") || strings.HasPrefix(target.Path, "//") || strings.ContainsAny(target.Path, "\\\r\n\x00") {
		return "", gitconnector.ErrOAuthAuthorization
	}
	query := target.Query()
	query.Set("gitAuthorization", "error")
	if approved {
		query.Set("gitAuthorization", "ok")
	}
	query.Set("connectorId", connectorID)
	target.RawQuery = query.Encode()
	return target.String(), nil
}
