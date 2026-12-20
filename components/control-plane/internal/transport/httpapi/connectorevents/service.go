package connectorevents

import (
	"context"
	"errors"
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/webhookconfig"
)

type serviceView struct {
	ListenAddress string `json:"listenAddress"`
	webhookconfig.Config
}

func (h *Handler) serviceConfig(ctx context.Context) (webhookconfig.Config, error) {
	if h.config.ServiceSettings == nil {
		return webhookconfig.Config{PublicBaseURL: h.config.PublicBaseURL}, nil
	}
	return h.config.ServiceSettings.Get(ctx)
}

func (h *Handler) publicBaseURL(ctx context.Context) (string, error) {
	value, err := h.serviceConfig(ctx)
	return value.PublicBaseURL, err
}

func (h *Handler) service(w http.ResponseWriter, r *http.Request) {
	if !requireOperator(w, r) {
		return
	}
	value, err := h.serviceConfig(r.Context())
	if err != nil {
		unavailable(w, r)
		return
	}
	response.OK(w, r, serviceView{ListenAddress: h.config.ListenAddress, Config: value})
}

func (h *Handler) saveService(w http.ResponseWriter, r *http.Request) {
	if !requireOperator(w, r) {
		return
	}
	var input struct {
		PublicBaseURL        *string `json:"publicBaseUrl"`
		ConsolePublicBaseURL *string `json:"consolePublicBaseUrl"`
		ExpectedRevision     *uint64 `json:"expectedRevision"`
	}
	if decode.JSONBody(r, &input, decode.DefaultBodyLimit) != nil || input.PublicBaseURL == nil || input.ConsolePublicBaseURL == nil || input.ExpectedRevision == nil {
		invalidServiceConfig(w, r)
		return
	}
	if h.config.ServiceSettings == nil {
		unavailable(w, r)
		return
	}
	value, err := h.config.ServiceSettings.Save(r.Context(), *input.PublicBaseURL, *input.ConsolePublicBaseURL, *input.ExpectedRevision)
	switch {
	case errors.Is(err, webhookconfig.ErrConflict):
		response.Failure(w, r, response.Fault{Status: 409, Code: "connector-events.conflict", Info: "Webhook service settings have changed."})
	case errors.Is(err, webhookconfig.ErrInvalid):
		invalidServiceConfig(w, r)
	case err != nil:
		unavailable(w, r)
	default:
		response.OK(w, r, serviceView{ListenAddress: h.config.ListenAddress, Config: value})
	}
}

func invalidServiceConfig(w http.ResponseWriter, r *http.Request) {
	response.Failure(w, r, response.Fault{Status: 400, Code: "connector-events.invalid_service", Info: "publicBaseUrl and consolePublicBaseUrl must be empty or HTTP(S) origins; expectedRevision is required."})
}
