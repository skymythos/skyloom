package runtimeadmin

import (
	"context"
	"net/http"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type resourceUpgradeService interface {
	PlanResourceUpgrade(context.Context, iam.Principal, string) (developmentenvironment.ResourceUpgradePlan, error)
	UpgradeResources(context.Context, iam.Principal, developmentenvironment.ResourceUpgradeRequest) (developmentenvironment.Environment, error)
}

var _ resourceUpgradeService = (*developmentenvironment.Service)(nil)

func (h *Handler) resourceUpgradePlan(w http.ResponseWriter, r *http.Request) {
	if !noQuery(w, r) {
		return
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	service, ok := h.services.DevelopmentEnvironments.(resourceUpgradeService)
	if !ok {
		fail(w, r, http.StatusServiceUnavailable, "development_environment.unavailable", "Resource upgrade service is unavailable.")
		return
	}
	value, err := service.PlanResourceUpgrade(r.Context(), p, "")
	if err != nil {
		developmentFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) upgradeResources(w http.ResponseWriter, r *http.Request) {
	if !noQuery(w, r) {
		return
	}
	var request developmentenvironment.ResourceUpgradeRequest
	if !body(w, r, &request) || !environmentID(w, r, request.ID) {
		return
	}
	if strings.TrimSpace(request.Size) == "" || request.ExpectedRevision == 0 {
		invalid(w, r)
		return
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	service, ok := h.services.DevelopmentEnvironments.(resourceUpgradeService)
	if !ok {
		fail(w, r, http.StatusServiceUnavailable, "development_environment.unavailable", "Resource upgrade service is unavailable.")
		return
	}
	value, err := service.UpgradeResources(r.Context(), p, request)
	if err != nil {
		developmentFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}
