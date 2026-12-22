package identityhttp

import (
	"context"
	"errors"
	"net/http"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type WorkspaceRoleExtension interface {
	HydrateWorkspaceAccess(ctx context.Context, workspaceID string, access iam.WorkspaceAccess) (iam.WorkspaceAccess, error)
	HydratePlatformUsers(ctx context.Context, users []iam.PlatformUserView) ([]iam.PlatformUserView, error)
	AssignInvitationRoles(ctx context.Context, actor iam.Principal, workspaceID, invitationID string, roleIDs []string) error
	SetMemberRoles(ctx context.Context, actor iam.Principal, workspaceID, userID string, roleIDs []string) error
}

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

func (h *Handler) workspaceAccessGet(w http.ResponseWriter, r *http.Request) {
	principal, workspaceID, ok := h.workspaceQuery(w, r)
	if !ok {
		return
	}
	value, err := h.organizations.ListWorkspaceAccess(r.Context(), principal, workspaceID)
	if err != nil {
		identityFailure(w, r, err)
		return
	}
	if h.workspaceRoles != nil {
		value, err = h.workspaceRoles.HydrateWorkspaceAccess(r.Context(), workspaceID, value)
		if err != nil {
			identityFailure(w, r, err)
			return
		}
	}
	response.OK(w, r, value)
}

type workspaceAccessCommand struct {
	WorkspaceID  string            `json:"workspaceId"`
	UserID       string            `json:"userId,omitempty"`
	InvitationID string            `json:"invitationId,omitempty"`
	Email        string            `json:"email,omitempty"`
	DisplayName  string            `json:"displayName,omitempty"`
	Role         iam.WorkspaceRole `json:"role,omitempty"`
	RoleIDs      []string          `json:"roleIds,omitempty"`
}

func (h *Handler) workspaceAccessMemberCreate(w http.ResponseWriter, r *http.Request) {
	// Every outcome is non-cacheable because a successful response contains
	// the only plaintext copy of the generated initial password.
	w.Header().Set("Cache-Control", "no-store")
	input, principal, ok := h.workspaceAccessCommand(w, r)
	if !ok || strings.TrimSpace(input.Email) == "" || strings.TrimSpace(input.DisplayName) == "" || input.Role == "" {
		if ok {
			invalidRequest(w, r)
		}
		return
	}
	value, err := h.organizations.CreateWorkspaceMember(r.Context(), principal, input.WorkspaceID, input.Email, input.DisplayName, input.Role)
	if err != nil {
		if errors.Is(err, iam.ErrConflict) {
			response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "workspace_access.account_exists", Info: "该邮箱已存在账户，原密码未被修改。"})
			return
		}
		identityFailure(w, r, err)
		return
	}
	response.Created(w, r, value)
}

func (h *Handler) workspaceAccessMemberAdd(w http.ResponseWriter, r *http.Request) {
	input, principal, ok := h.workspaceAccessCommand(w, r)
	if !ok || strings.TrimSpace(input.UserID) == "" || input.Role == "" {
		if ok {
			invalidRequest(w, r)
		}
		return
	}
	result, err := h.organizations.AddExistingWorkspaceMember(r.Context(), principal, input.WorkspaceID, input.UserID, input.Role)
	if err != nil {
		identityFailure(w, r, err)
		return
	}
	if h.workspaceRoles != nil && len(input.RoleIDs) > 0 {
		if roleErr := h.workspaceRoles.SetMemberRoles(r.Context(), principal, input.WorkspaceID, input.UserID, input.RoleIDs); roleErr != nil {
			identityFailure(w, r, roleErr)
			return
		}
		result.RoleIDs = append([]string(nil), input.RoleIDs...)
	}
	response.Created(w, r, result)
}

func (h *Handler) workspaceAccessCommand(w http.ResponseWriter, r *http.Request) (workspaceAccessCommand, iam.Principal, bool) {
	if !requireMethod(w, r, http.MethodPost) || !h.hasOrganizations(w, r) {
		return workspaceAccessCommand{}, iam.Principal{}, false
	}
	principal, ok := h.principal(w, r)
	if !ok {
		return workspaceAccessCommand{}, iam.Principal{}, false
	}
	var input workspaceAccessCommand
	if !jsonBody(w, r, &input) || strings.TrimSpace(input.WorkspaceID) == "" {
		return workspaceAccessCommand{}, iam.Principal{}, false
	}
	return input, principal, true
}

func (h *Handler) workspaceAccessInvite(w http.ResponseWriter, r *http.Request) {
	input, principal, ok := h.workspaceAccessCommand(w, r)
	if !ok || strings.TrimSpace(input.Email) == "" || input.Role == "" {
		if ok {
			invalidRequest(w, r)
		}
		return
	}
	value, err := h.organizations.InviteWorkspaceMember(r.Context(), principal, input.WorkspaceID, input.Email, input.Role)
	if err != nil {
		identityFailure(w, r, err)
		return
	}
	if h.workspaceRoles != nil && len(input.RoleIDs) > 0 {
		if roleErr := h.workspaceRoles.AssignInvitationRoles(r.Context(), principal, input.WorkspaceID, value.Invitation.ID, input.RoleIDs); roleErr != nil {
			identityFailure(w, r, roleErr)
			return
		}
		value.Invitation.RoleIDs = append([]string(nil), input.RoleIDs...)
	}
	response.Created(w, r, value)
}

func (h *Handler) workspaceAccessMemberUpdate(w http.ResponseWriter, r *http.Request) {
	input, principal, ok := h.workspaceAccessCommand(w, r)
	if !ok || strings.TrimSpace(input.UserID) == "" || input.Role == "" {
		if ok {
			invalidRequest(w, r)
		}
		return
	}
	if err := h.organizations.UpdateWorkspaceMember(r.Context(), principal, input.WorkspaceID, input.UserID, input.Role); err != nil {
		identityFailure(w, r, err)
		return
	}
	if h.workspaceRoles != nil && len(input.RoleIDs) > 0 {
		if roleErr := h.workspaceRoles.SetMemberRoles(r.Context(), principal, input.WorkspaceID, input.UserID, input.RoleIDs); roleErr != nil {
			identityFailure(w, r, roleErr)
			return
		}
	}
	response.OK(w, r, map[string]bool{"updated": true})
}
