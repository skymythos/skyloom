package capabilityhttp

import (
	"net/http"
	"strings"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type skillSaveResponse struct {
	skillworkspace.Draft
	RuntimeVersion string `json:"runtimeVersion,omitempty"`
}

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
	runtimeVersion := ""
	if h.config.Capabilities != nil {
		if capVal, capErr := h.config.Capabilities.GetManaged(r.Context(), principal, value.Scope, value.WorkspaceID, capabilityregistry.KindSkill, value.Name); capErr == nil {
			runtimeVersion = strings.TrimSpace(capVal.Tags["preview"])
			if runtimeVersion == "" {
				runtimeVersion = strings.TrimSpace(capVal.Tags["latest"])
			}
		}
	}
	response.OK(w, r, skillSaveResponse{Draft: value, RuntimeVersion: runtimeVersion})
}
