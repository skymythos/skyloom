package capabilityhttp

import (
	"net/http"

	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func (h *Handler) skillDraftSave(w http.ResponseWriter, r *http.Request) {
	principal, ok := h.commandPrincipal(w, r)
	if !ok {
		return
	}
	service := h.config.SkillWorkspace
	if service == nil {
		h.unavailable(w, r, "capability.skill_draft.unavailable", "Skill save service is unavailable.")
		return
	}
	var request skillworkspace.SaveRequest
	if !h.json(w, r, &request) {
		return
	}
	value, err := service.Save(r.Context(), principal, request)
	if err != nil {
		h.skillDraftFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}
