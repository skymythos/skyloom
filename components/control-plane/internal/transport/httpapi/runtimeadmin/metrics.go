package runtimeadmin

import (
	"context"
	"net/http"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	development "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type developmentMetricsService interface {
	Metrics(context.Context, identity.Principal, string, string) (development.EnvironmentMetrics, error)
}

func (h *Handler) developmentEnvironmentMetrics(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "id", Required: true}, decode.Field{Name: "window", Required: false})
	if !ok {
		return
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	service, ok := h.services.DevelopmentEnvironments.(developmentMetricsService)
	if !ok {
		developmentFailure(w, r, development.ErrLifecycle)
		return
	}
	value, err := service.Metrics(r.Context(), p, values.String("id"), values.String("window"))
	if err != nil {
		developmentFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}
