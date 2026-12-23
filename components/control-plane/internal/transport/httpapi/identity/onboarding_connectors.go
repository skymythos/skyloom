package identityhttp

import (
	"context"
	"errors"
	"net/http"

	connectordefinition "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/definition"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// OnboardingConnectors 只提供当前账户可访问工作区的隐藏策略标识。
type OnboardingConnectors interface {
	HiddenConnectorIDs(context.Context, iam.Principal, string) ([]string, error)
}

func (h *Handler) onboardingHiddenConnectors(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !requireMethod(w, r, http.MethodGet) {
		return
	}
	principal, ok := h.principal(w, r)
	if !ok {
		return
	}
	values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}}})
	if err != nil {
		invalidRequest(w, r)
		return
	}
	if h.onboardingConnectors == nil {
		unavailable(w, r)
		return
	}
	ids, err := h.onboardingConnectors.HiddenConnectorIDs(r.Context(), principal, values.String("workspaceId"))
	if err != nil {
		onboardingConnectorFailure(w, r, err)
		return
	}
	if ids == nil {
		ids = []string{}
	}
	response.OK(w, r, struct {
		IDs []string `json:"ids"`
	}{IDs: ids})
}

func onboardingConnectorFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, connectordefinition.ErrForbidden):
		authFailure(w, r, authz.ErrForbidden)
	case errors.Is(err, connectordefinition.ErrInvalid):
		invalidRequest(w, r)
	default:
		response.Failure(w, r, response.Fault{Status: http.StatusInternalServerError, Code: "identity.operation_failed", Info: "The connector visibility could not be read."})
	}
}
