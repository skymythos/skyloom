package identity

import "context"

// AuthorizeWorkspaceCredentials 核对持久化工作区生命周期，不依赖创建凭据的管理员会话。
func (s *Service) AuthorizeWorkspaceCredentials(ctx context.Context, workspaceID string) error {
	workspace, err := s.repository.FindWorkspace(ctx, workspaceID)
	if err != nil || workspace.Status != "active" {
		return ErrForbidden
	}
	organization, err := s.repository.FindOrganization(ctx, workspace.OrganizationID)
	if err != nil || organization.Status != OrganizationActive {
		return ErrForbidden
	}
	return nil
}

// AuthorizePersonalCredentials 每次后台取用都重建当前身份；离开目标工作区即终止委托。
func (s *Service) AuthorizePersonalCredentials(ctx context.Context, userID, workspaceID string) error {
	principal, err := s.ResolveActivePrincipal(ctx, userID)
	if err != nil || principal.Kind == UserKindService {
		return ErrForbidden
	}
	if workspaceID == "" {
		return nil
	}
	if err := s.AuthorizeWorkspaceCredentials(ctx, workspaceID); err != nil {
		return err
	}
	for _, membership := range principal.Memberships {
		if membership.WorkspaceID == workspaceID {
			return nil
		}
	}
	return ErrForbidden
}
