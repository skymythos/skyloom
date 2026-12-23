package identity

import "context"

// WorkspaceDirectoryMember is the read-only view of one active Workspace
// member. Every member of the Workspace can read it, so it omits the email,
// the role, and the join time that only administrators see.
type WorkspaceDirectoryMember struct {
	UserID      string     `json:"userId"`
	DisplayName string     `json:"displayName"`
	Kind        UserKind   `json:"kind"`
	Status      UserStatus `json:"status"`
}

// ListWorkspaceMemberDirectory returns the active members of a Workspace for
// pickers such as approver selection. Any member of the Workspace and the
// platform operators can read it. Invitations are never included, and the
// repository already leaves out service identities.
func (s *Service) ListWorkspaceMemberDirectory(ctx context.Context, principal Principal, workspaceID string) ([]WorkspaceDirectoryMember, error) {
	if !canReadMemberDirectory(principal, workspaceID) {
		return nil, ErrForbidden
	}
	members, err := s.repository.ListWorkspaceMembers(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	directory := make([]WorkspaceDirectoryMember, 0, len(members))
	for _, member := range members {
		if member.Status != UserActive {
			continue
		}
		kind := member.Kind
		if kind == "" {
			kind = UserKindHuman
		}
		directory = append(directory, WorkspaceDirectoryMember{UserID: member.UserID, DisplayName: member.DisplayName, Kind: kind, Status: member.Status})
	}
	return directory, nil
}

func canReadMemberDirectory(principal Principal, workspaceID string) bool {
	if principal.SubjectID == "" || workspaceID == "" {
		return false
	}
	return principal.CanAccessWorkspace(workspaceID) || principal.CanOperatePlatform()
}
