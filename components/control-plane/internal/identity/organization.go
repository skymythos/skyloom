package identity

import (
	"context"
	"errors"
	"regexp"
	"strings"
)

var organizationSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,62}[a-z0-9]$`)

type CreateOrganizationInput struct {
	Slug         string
	Name         string
	FirstAdminID string
}

func (principal Principal) CanAdministerOrganization(organizationID string) bool {
	if principal.CanGovernTeam() && organizationID == DefaultOrganizationID {
		return true
	}
	for _, membership := range principal.OrganizationMemberships {
		if membership.OrganizationID == organizationID && membership.Role == OrganizationAdmin {
			return true
		}
	}
	return false
}

func (s *Service) CreateOrganization(ctx context.Context, principal Principal, input CreateOrganizationInput) (Organization, error) {
	if !principal.CanGovernTeam() && !HasAuthorizerGrant(ctx, GrantPlatformWorkspacesManage, "") {
		return Organization{}, ErrAuthenticationFailed
	}
	return Organization{}, ErrConflict
}

func (s *Service) ListOrganizations(ctx context.Context, principal Principal) ([]Organization, error) {
	return s.repository.ListOrganizations(ctx, principal.SubjectID, principal.HasRole(RoleSystemAdmin))
}

func (s *Service) CountOrganizationMembers(ctx context.Context, principal Principal, organizationID string) (int, error) {
	if !principal.CanAdministerOrganization(organizationID) {
		return 0, ErrAuthenticationFailed
	}
	return s.repository.CountOrganizationMembers(ctx, organizationID)
}

func (s *Service) ListLoginOrganizations(ctx context.Context) ([]Organization, error) {
	values, err := s.repository.ListOrganizations(ctx, "", true)
	if err != nil {
		return nil, err
	}
	active := make([]Organization, 0, len(values))
	for _, value := range values {
		if value.Status == OrganizationActive {
			active = append(active, value)
		}
	}
	return active, nil
}

func (s *Service) ArchiveOrganization(ctx context.Context, principal Principal, organizationID string, expectedRevision uint64) (Organization, error) {
	if (!principal.CanGovernTeam() && !HasAuthorizerGrant(ctx, GrantPlatformWorkspacesManage, "")) || organizationID == DefaultOrganizationID {
		return Organization{}, ErrAuthenticationFailed
	}
	organization, err := s.repository.FindOrganization(ctx, organizationID)
	if err != nil {
		return Organization{}, err
	}
	if organization.Status == OrganizationArchived {
		return organization, nil
	}
	now := s.now().UTC()
	organization.Status = OrganizationArchived
	organization.ArchivedAt = &now
	organization.UpdatedAt = now
	return s.repository.SaveOrganization(ctx, organization, expectedRevision)
}

// ErrOrganizationInactive 表示组织已停用，区别于读取组织状态失败。
var ErrOrganizationInactive = errors.New("organization is archived")

func activeOrganization(organization Organization) error {
	if organization.Status != OrganizationActive {
		return ErrOrganizationInactive
	}
	return nil
}

// CanUseOrganization closes the connector boundary when an Organization is
// archived. Connector state is intentionally retained for audit and recovery,
// but it cannot authorize new login, grant, sync, or configuration actions.
func (s *Service) CanUseOrganization(ctx context.Context, organizationID string) error {
	organization, err := s.repository.FindOrganization(ctx, strings.TrimSpace(organizationID))
	if err != nil {
		return err
	}
	return activeOrganization(organization)
}

// CanUseWorkspaceOrganization resolves the Organization from authoritative
// Workspace state before a caller creates new mutable work in that tenant.
func (s *Service) CanUseWorkspaceOrganization(ctx context.Context, workspaceID string) error {
	workspace, err := s.repository.FindWorkspace(ctx, strings.TrimSpace(workspaceID))
	if err != nil {
		return err
	}
	return s.CanUseOrganization(ctx, workspace.OrganizationID)
}

// AuthorizeConnectorTask is the live membership guard used by task-scoped
// Connector delegations. It intentionally does not accept a browser session.
func (s *Service) AuthorizeConnectorTask(ctx context.Context, userID, organizationID, workspaceID string) error {
	user, err := s.repository.FindUserByID(ctx, strings.TrimSpace(userID))
	if err != nil || user.Status != UserActive {
		return ErrAuthenticationFailed
	}
	workspace, err := s.repository.FindWorkspace(ctx, strings.TrimSpace(workspaceID))
	if err != nil || workspace.OrganizationID != strings.TrimSpace(organizationID) {
		return ErrAuthenticationFailed
	}
	if err = s.CanUseOrganization(ctx, workspace.OrganizationID); err != nil {
		return ErrAuthenticationFailed
	}
	memberships, err := s.repository.ListMemberships(ctx, user.ID)
	if err != nil {
		return err
	}
	for _, membership := range memberships {
		if membership.WorkspaceID == workspace.ID && membership.OrganizationID == workspace.OrganizationID {
			return nil
		}
	}
	return ErrAuthenticationFailed
}

// CanSwitchProvider is the connector boundary's fail-closed guard. An Org
// with active identity bindings must complete an explicit rebind workflow
// before another IM can become active.
func (s *Service) CanSwitchProvider(ctx context.Context, organizationID, currentProvider, nextProvider string) error {
	if currentProvider == nextProvider {
		return nil
	}
	count, err := s.repository.CountActiveIdentityLinks(ctx, organizationID, currentProvider)
	if err != nil {
		return err
	}
	if count > 0 {
		return ErrConflict
	}
	return nil
}
