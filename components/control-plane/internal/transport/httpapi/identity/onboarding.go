package identityhttp

import (
	"context"
	"errors"
	"net/http"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// AccountOnboarding 是当前账户首次使用流程偏好的窄依赖。
type AccountOnboarding interface {
	GetAccountOnboarding(context.Context, iam.Principal) (iam.AccountOnboarding, error)
	SaveAccountOnboarding(context.Context, iam.Principal, iam.SaveAccountOnboardingInput) (iam.AccountOnboarding, error)
}

func (h *Handler) onboardingGet(w http.ResponseWriter, r *http.Request) {
	principal, ok := h.onboardingRequest(w, r, http.MethodGet)
	if !ok {
		return
	}
	value, err := h.onboarding.GetAccountOnboarding(r.Context(), principal)
	if err != nil {
		onboardingFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

type saveOnboardingRequest struct {
	Action           string  `json:"action"`
	ExpectedRevision *uint64 `json:"expectedRevision"`
}

func (h *Handler) onboardingSave(w http.ResponseWriter, r *http.Request) {
	principal, ok := h.onboardingRequest(w, r, http.MethodPost)
	if !ok {
		return
	}
	var input saveOnboardingRequest
	if !jsonBody(w, r, &input) {
		return
	}
	if input.ExpectedRevision == nil {
		invalidRequest(w, r)
		return
	}
	value, err := h.onboarding.SaveAccountOnboarding(r.Context(), principal, iam.SaveAccountOnboardingInput{
		Action: input.Action, ExpectedRevision: *input.ExpectedRevision,
	})
	if err != nil {
		onboardingFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func onboardingFailure(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, iam.ErrInvalid) {
		invalidRequest(w, r)
		return
	}
	identityFailure(w, r, err)
}

func (h *Handler) onboardingRequest(w http.ResponseWriter, r *http.Request, method string) (iam.Principal, bool) {
	w.Header().Set("Cache-Control", "no-store")
	if !requireMethod(w, r, method) || !validQuery(w, r, decode.Spec{}) {
		return iam.Principal{}, false
	}
	principal, ok := h.principal(w, r)
	if !ok {
		return iam.Principal{}, false
	}
	if h.onboarding == nil {
		unavailable(w, r)
		return iam.Principal{}, false
	}
	return principal, true
}
