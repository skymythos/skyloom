package platformconfighttp

import (
	"net/http"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
)

func (h *Handler) gatewayKeyManagement(w http.ResponseWriter, r *http.Request, operation string) {
	registry := h.config.LLMGateways
	if operation == "llm-gateway/key-management" {
		query, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "gatewayId", Required: true}}})
		if err != nil {
			h.invalid(w, r)
			return
		}
		status, err := registry.KeyManagementStatus(r.Context(), query.String("gatewayId"))
		h.writeGateway(w, r, status, err)
		return
	}
	var input llmgateway.KeyManagementRequest
	if !h.json(w, r, &input) {
		return
	}
	if operation == "llm-gateway/key-management/verify" {
		status, err := registry.VerifyKeyManagement(r.Context(), input)
		h.writeGateway(w, r, status, err)
		return
	}
	status, err := registry.SaveKeyManagement(r.Context(), input)
	h.writeGateway(w, r, status, err)
}
