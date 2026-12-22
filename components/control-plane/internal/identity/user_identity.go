package identity

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// LinkedIdentity 返回用户在组织中已绑定的企业身份，并复核账号与组织状态。
func (s *Service) LinkedIdentity(ctx context.Context, organization, provider, user string) (IdentityLink, error) {
	link, err := s.repository.FindUserIdentityLink(ctx, organization, provider, user)
	if err != nil {
		return IdentityLink{}, err
	}
	_, err = s.ResolveLinkedPrincipal(ctx, ExternalIdentityReference{OrganizationID: link.OrganizationID, ConnectionID: link.ConnectionID, Provider: link.Provider, ExternalTenantID: link.ExternalTenantID, Issuer: link.Issuer, Subject: link.Subject})
	return link, err
}

// FindUserIdentityLink 读取用户在指定组织与提供方下的有效企业身份。
func (r *PostgresRepository) FindUserIdentityLink(ctx context.Context, organization, provider, user string) (IdentityLink, error) {
	var link IdentityLink
	err := r.query.QueryRow(ctx, `SELECT organization_id::text,connection_id,provider,external_tenant_id,issuer,subject,user_id::text,status,created_at,deactivated_at FROM identity_links WHERE organization_id=$1 AND provider=$2 AND user_id=$3 AND status='active' AND deactivated_at IS NULL`, organization, provider, user).Scan(&link.OrganizationID, &link.ConnectionID, &link.Provider, &link.ExternalTenantID, &link.Issuer, &link.Subject, &link.UserID, &link.Status, &link.CreatedAt, &link.DeactivatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return link, err
}

func filterUUIDStrings(raw []string) []string {
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, value := range raw {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		if _, err := uuid.Parse(trimmed); err != nil {
			continue
		}
		if _, dup := seen[trimmed]; dup {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

type RoleBindingLoader interface {
	LoadUserRoleIDs(ctx context.Context, userID string) ([]string, map[string][]string, error)
}

type InvitationAcceptedBinder func(ctx context.Context, invitationID, workspaceID, email string) error

type ExternalLoginBinder func(ctx context.Context, userID, provider string, externalGroups []string) error

// WorkspaceMemberRemovedCleaner clears authorization bindings after a member is removed from a workspace.
type WorkspaceMemberRemovedCleaner func(ctx context.Context, workspaceID, userID string) error

// UserDeletedCleaner clears authorization bindings after a user is soft-deleted.
type UserDeletedCleaner func(ctx context.Context, userID string) error

func (s *Service) SetRoleBindingLoader(loader RoleBindingLoader) error {
	if s == nil {
		return errors.New("identity service is nil")
	}
	if loader == nil {
		return errors.New("role binding loader is nil")
	}
	if s.roleBindingLoader != nil {
		return errors.New("role binding loader already configured")
	}
	s.roleBindingLoader = loader
	return nil
}

func (s *Service) SetInvitationAcceptedBinder(binder InvitationAcceptedBinder) error {
	if s == nil {
		return errors.New("identity service is nil")
	}
	if binder == nil {
		return errors.New("invitation accepted binder is nil")
	}
	if s.invitationAcceptedBinder != nil {
		return errors.New("invitation accepted binder already configured")
	}
	s.invitationAcceptedBinder = binder
	return nil
}

func (s *Service) SetExternalLoginBinder(binder ExternalLoginBinder) error {
	if s == nil {
		return errors.New("identity service is nil")
	}
	if binder == nil {
		return errors.New("external login binder is nil")
	}
	if s.externalLoginBinder != nil {
		return errors.New("external login binder already configured")
	}
	s.externalLoginBinder = binder
	return nil
}

// SetWorkspaceMemberRemovedCleaner registers an optional cleanup hook called after workspace member removal.
func (s *Service) SetWorkspaceMemberRemovedCleaner(cleaner WorkspaceMemberRemovedCleaner) error {
	if s == nil {
		return errors.New("identity service is nil")
	}
	if cleaner == nil {
		return errors.New("workspace member removed cleaner is nil")
	}
	if s.memberRemovedCleaner != nil {
		return errors.New("workspace member removed cleaner already configured")
	}
	s.memberRemovedCleaner = cleaner
	return nil
}

// SetUserDeletedCleaner registers an optional cleanup hook called after a user is soft-deleted.
func (s *Service) SetUserDeletedCleaner(cleaner UserDeletedCleaner) error {
	if s == nil {
		return errors.New("identity service is nil")
	}
	if cleaner == nil {
		return errors.New("user deleted cleaner is nil")
	}
	if s.userDeletedCleaner != nil {
		return errors.New("user deleted cleaner already configured")
	}
	s.userDeletedCleaner = cleaner
	return nil
}

func findPublicWorkspace(ctx context.Context, repository Repository, organizationID string) (Workspace, error) {
	workspaces, err := repository.ListWorkspaces(ctx, organizationID, false)
	if err != nil {
		return Workspace{}, err
	}
	for _, workspace := range workspaces {
		if workspace.Public {
			return workspace, nil
		}
	}
	return Workspace{}, ErrNotFound
}

func (s *Service) IsPublicWorkspace(ctx context.Context, workspaceID string) (bool, error) {
	workspace, err := s.repository.FindWorkspace(ctx, strings.TrimSpace(workspaceID))
	if err != nil {
		return false, err
	}
	return workspace.Public, nil
}

func (s *Service) WorkspaceOrganization(ctx context.Context, workspaceID string) (string, error) {
	workspace, err := s.repository.FindWorkspace(ctx, strings.TrimSpace(workspaceID))
	if err != nil {
		return "", err
	}
	return workspace.OrganizationID, nil
}
