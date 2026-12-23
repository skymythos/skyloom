package identityhttp

import (
	"context"
	"net/http"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type workspaceSettings interface {
	GetWorkspaceSettings(context.Context, iam.Principal, string) (iam.Workspace, error)
	UpdateWorkspaceSettings(context.Context, iam.Principal, iam.UpdateWorkspaceInput) (iam.Workspace, error)
}

func (h *Handler) workspaceSettingsGet(w http.ResponseWriter, r *http.Request) {
	principal, workspaceID, ok := h.workspaceQuery(w, r)
	if !ok {
		return
	}
	service, ok := h.organizations.(workspaceSettings)
	if !ok {
		response.Failure(w, r, response.Fault{Status: http.StatusServiceUnavailable, Code: "identity.service_unavailable", Info: "Workspace settings are unavailable."})
		return
	}
	value, err := service.GetWorkspaceSettings(r.Context(), principal, workspaceID)
	if err != nil {
		identityFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) workspaceSettingsUpdate(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) || !h.hasOrganizations(w, r) {
		return
	}
	principal, ok := h.principal(w, r)
	if !ok {
		return
	}
	var input iam.UpdateWorkspaceInput
	if !jsonBody(w, r, &input) {
		return
	}
	service, ok := h.organizations.(workspaceSettings)
	if !ok {
		response.Failure(w, r, response.Fault{Status: http.StatusServiceUnavailable, Code: "identity.service_unavailable", Info: "Workspace settings are unavailable."})
		return
	}
	value, err := service.UpdateWorkspaceSettings(r.Context(), principal, input)
	if err != nil {
		identityFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}
