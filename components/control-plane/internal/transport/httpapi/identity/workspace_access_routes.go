package identityhttp

import (
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// serveWorkspaceAccess routes the Workspace member and invitation operations.
// ServeHTTP calls it for every path that it does not route itself.
func (h *Handler) serveWorkspaceAccess(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/v1/workspace-access/get":
		h.workspaceAccessGet(w, r)
	case "/api/v1/workspace-access/invite":
		h.workspaceAccessInvite(w, r)
	case "/api/v1/workspace-access/member-create":
		h.workspaceAccessMemberCreate(w, r)
	case "/api/v1/workspace-access/member-directory":
		h.workspaceAccessMemberDirectory(w, r)
	case "/api/v1/workspace-access/candidates":
		h.workspaceAccessCandidates(w, r)
	case "/api/v1/workspace-access/member-add":
		h.workspaceAccessMemberAdd(w, r)
	case "/api/v1/workspace-access/member-update":
		h.workspaceAccessMemberUpdate(w, r)
	case "/api/v1/workspace-access/member-remove":
		h.workspaceAccessMemberRemove(w, r)
	case "/api/v1/workspace-access/invitation-revoke":
		h.workspaceAccessInvitationRevoke(w, r)
	default:
		response.Failure(w, r, response.Fault{Status: http.StatusNotFound, Code: "http.not_found", Info: "Endpoint not found."})
	}
}
