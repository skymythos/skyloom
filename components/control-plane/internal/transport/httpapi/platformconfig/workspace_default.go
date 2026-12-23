package platformconfighttp

import (
	"net/http"

	modelpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/policy"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func (h *Handler) workspaceDefault(w http.ResponseWriter, r *http.Request, operation string) {
	if h.config.ModelPolicies == nil {
		h.unavailable(w, r, "workspace_models")
		return
	}
	principal, ok := h.principal(w, r, false)
	if !ok {
		return
	}
	if operation == "governance/model-default-get" {
		values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}}})
		if err != nil {
			h.invalid(w, r)
			return
		}
		value, err := h.config.ModelPolicies.GetDefault(r.Context(), principal, values.String("workspaceId"))
		if err != nil {
			h.experienceFailure(w, r, err)
			return
		}
		response.OK(w, r, value)
		return
	}
	var input modelpolicy.SelectWorkspaceAgentModelRequest
	if !h.json(w, r, &input) {
		return
	}
	if _, err := authz.RequireWorkspaceAdmin(r.Context(), input.WorkspaceID); err != nil {
		h.authFailure(w, r, err)
		return
	}
	value, err := h.config.ModelPolicies.SelectDefault(r.Context(), principal, input)
	h.writeExperience(w, r, value, err, input.ExpectedRevision == 0)
}
