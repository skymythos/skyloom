package application

import (
	"net/http"

	autopilotservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/edition"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/autopilotim"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
)

func newEditionInternalGatewayServer(_ edition.SecretVaultHandle, _ *llmgateway.AESKeyProvider, _ *execution) (*http.Server, error) {
	return nil, nil
}

func newEditionPreviewResolveServer(_ *execution) (*http.Server, error) {
	return nil, nil
}

func mountLateInternalRoutes(_ *http.ServeMux, _ foundation, _ services, _ *execution, _ coworkLayer, _ ...*autopilotservice.Service) {
}

func installEditionGroupSchedule(_ *lifecycle, _ *http.ServeMux, _ foundation, _ services, _ *autopilotservice.Service, _ *autopilotim.Supervisor, _ *openapikey.Service, _ func(http.Handler) http.Handler, _ larkModule) error {
	return nil
}
