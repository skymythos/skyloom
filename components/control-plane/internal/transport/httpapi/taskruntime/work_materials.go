package taskruntime

import (
	"context"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	"net/http"
)

type workMaterialDecider interface {
	DecideWorkMaterials(context.Context, iam.Principal, nativereport.MaterialDecision) (nativereport.Work, error)
}

func (h *Handler) decideWorkMaterials(w http.ResponseWriter, r *http.Request) {
	var q nativereport.MaterialDecision
	if !body(w, r, &q) {
		return
	}
	if !q.Valid() {
		invalid(w, r)
		return
	}
	p, ok := workspace(w, r, q.WorkspaceID)
	if !ok {
		return
	}
	service, ok := h.services.Works.(workMaterialDecider)
	if !ok {
		unavailable(w, r, "work.materials_unavailable", "Work material decisions unavailable.")
		return
	}
	value, err := service.DecideWorkMaterials(r.Context(), p, q)
	if errors.Is(err, nativereport.ErrConflict) {
		fail(w, r, http.StatusConflict, "work.material_conflict", "Material version changed. Refresh and try again.")
		return
	}
	if err != nil {
		workReadFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}
