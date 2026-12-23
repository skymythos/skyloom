package identityhttp

import (
	"net/http"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// workspaceQuery reads a GET operation that takes only workspaceId, then the
// principal. It writes the failure response itself when it returns false.
func (h *Handler) workspaceQuery(w http.ResponseWriter, r *http.Request) (iam.Principal, string, bool) {
	if !requireMethod(w, r, http.MethodGet) || !h.hasOrganizations(w, r) {
		return iam.Principal{}, "", false
	}
	values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}}})
	if err != nil {
		invalidRequest(w, r)
		return iam.Principal{}, "", false
	}
	principal, ok := h.principal(w, r)
	if !ok {
		return iam.Principal{}, "", false
	}
	return principal, values.String("workspaceId"), true
}

// workspaceAccessMemberDirectory lists the active members that any member of
// the Workspace can see, for example to pick an approver.
func (h *Handler) workspaceAccessMemberDirectory(w http.ResponseWriter, r *http.Request) {
	principal, workspaceID, ok := h.workspaceQuery(w, r)
	if !ok {
		return
	}
	members, err := h.organizations.ListWorkspaceMemberDirectory(r.Context(), principal, workspaceID)
	if err != nil {
		identityFailure(w, r, err)
		return
	}
	response.OK(w, r, members)
}
