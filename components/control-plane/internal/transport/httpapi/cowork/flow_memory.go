package agentshttp

import (
	"net/http"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type flowMemorySettingsRequest struct {
	WorkspaceID  string `json:"workspaceId"`
	DefinitionID string `json:"definitionId"`
	Enabled      *bool  `json:"enabled"`
}

func (h Handler) flowMemorySettings(w http.ResponseWriter, r *http.Request) {
	cmd, ok := decodeBody[flowMemorySettingsRequest](w, r)
	if !ok {
		return
	}
	p, err := authz.RequireWorkspace(r.Context(), cmd.WorkspaceID)
	if err != nil {
		failure(w, r, agentsservice.ErrForbidden)
		return
	}
	if cmd.Enabled == nil {
		failure(w, r, agentsservice.ErrInvalid)
		return
	}
	if err := h.Service.SetFlowMemory(r.Context(), p, cmd.WorkspaceID, cmd.DefinitionID, *cmd.Enabled); err != nil {
		failure(w, r, err)
		return
	}
	response.OK(w, r, map[string]bool{"enabled": *cmd.Enabled})
}

func (h Handler) flowMemoryReview(w http.ResponseWriter, r *http.Request) {
	cmd, ok := decodeBody[agentsservice.FlowMemoryDecision](w, r)
	if !ok {
		return
	}
	p, err := authz.RequireWorkspace(r.Context(), cmd.WorkspaceID)
	if err != nil {
		failure(w, r, agentsservice.ErrForbidden)
		return
	}
	item, err := h.Service.ReviewFlowMemory(r.Context(), p, cmd)
	if err != nil {
		failure(w, r, err)
		return
	}
	response.OK(w, r, item)
}
