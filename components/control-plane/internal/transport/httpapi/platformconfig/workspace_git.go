package platformconfighttp

import (
	"net/http"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func (h *Handler) workspaceGit(w http.ResponseWriter, r *http.Request, operation string) {
	if h.config.GitConnectors == nil {
		h.unavailable(w, r, "workspace_git_credentials")
		return
	}
	if _, ok := h.principal(w, r, false); !ok {
		return
	}
	if operation == "workspace-git-credential/status" {
		values, page, ok := h.gitListQuery(w, r, []decode.Field{{Name: "workspaceId", Required: true}, {Name: "connectorId"}})
		if !ok {
			return
		}
		if _, err := authz.RequireWorkspaceAdmin(r.Context(), values.String("workspaceId")); err != nil {
			h.authFailure(w, r, err)
			return
		}
		items, err := h.config.GitConnectors.StatusWorkspace(r.Context(), values.String("workspaceId"), values.String("connectorId"))
		if err != nil {
			h.gitFailure(w, r, err)
			return
		}
		response.List(w, r, http.StatusOK, pageSlice(items, page), len(items))
		return
	}
	if operation == "workspace-git-credential/set" {
		var input gitconnector.SetWorkspaceCredentialRequest
		if !h.json(w, r, &input) {
			return
		}
		item, err := h.config.GitConnectors.SetWorkspace(r.Context(), input)
		h.writeGit(w, r, item, err, false)
		return
	}
	var input gitconnector.DeleteWorkspaceCredentialRequest
	if !h.json(w, r, &input) {
		return
	}
	item, err := h.config.GitConnectors.DeleteWorkspace(r.Context(), input)
	h.writeGit(w, r, item, err, false)
}
