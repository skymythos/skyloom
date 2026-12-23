package integrations

import (
	"errors"
	"net/http"

	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
)

type CustomConnectorHTTP struct {
	Service      customconnector.Service
	OnAuthorized func(customconnector.FinishOutcome)
}

func (h CustomConnectorHTTP) Finish(writer http.ResponseWriter, request *http.Request) {
	if h.Service == nil {
		http.NotFound(writer, request)
		return
	}
	outcome, err := h.Service.Finish(request.Context(), customconnector.OAuthCallback{State: request.URL.Query().Get("state"), Code: request.URL.Query().Get("code"), Error: request.URL.Query().Get("error")})
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, customconnector.ErrProvider) {
			status = http.StatusBadGateway
		}
		if errors.Is(err, customconnector.ErrAuthorization) {
			status = http.StatusUnauthorized
		}
		http.Error(writer, http.StatusText(status), status)
		return
	}
	if h.OnAuthorized != nil {
		h.OnAuthorized(outcome)
	}
	location := outcome.ReturnTo
	if location == "" {
		location = "/w/" + outcome.WorkspaceID + "/connectors?custom=" + outcome.ConnectorID + "-connected"
	}
	http.Redirect(writer, request, location, http.StatusFound)
}
