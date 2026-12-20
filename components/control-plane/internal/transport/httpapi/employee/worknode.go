package employee

import (
	"net/http"

	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
)

type WorkNodeDefinition struct {
	EmployeeID  string             `json:"employeeId"`
	DisplayName string             `json:"displayName"`
	Spec        stageregistry.Spec `json:"spec"`
}

func (h *Handler) workNodeDefinition(w http.ResponseWriter, r *http.Request, p iam.Principal) {
	q, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}, {Name: "employeeId", Required: true}}})
	if err != nil {
		h.failure(w, r, domain.ErrInvalid)
		return
	}
	if h.config.WorkNodeDefinition == nil {
		h.failure(w, r, domain.ErrUnavailable)
		return
	}
	v, err := h.config.WorkNodeDefinition(r.Context(), p, q.String("workspaceId"), q.String("employeeId"))
	h.write(w, r, v, err)
}
