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

// ScopeGrantKind identifies fine-grained governance grants verified by transport RBAC middleware.
type ScopeGrantKind string

const (
	GrantPlatformUsersRead          ScopeGrantKind = "platform.users:read"
	GrantPlatformUsersManage        ScopeGrantKind = "platform.users:manage"
	GrantPlatformWorkspacesRead     ScopeGrantKind = "platform.workspaces:read"
	GrantPlatformWorkspacesManage   ScopeGrantKind = "platform.workspaces:manage"
	GrantPlatformCapabilitiesManage ScopeGrantKind = "platform.capabilities:manage"
	GrantWorkspaceSettingsRead      ScopeGrantKind = "workspace.settings:read"
	GrantWorkspaceSettingsManage    ScopeGrantKind = "workspace.settings:manage"
	GrantWorkspaceMembersRead       ScopeGrantKind = "workspace.members:read"
	GrantWorkspaceMembersManage     ScopeGrantKind = "workspace.members:manage"
)

// DeleteScope captures whether transport RBAC granted delete_own or delete_any.
type DeleteScope uint8

const (
	DeleteScopeNone DeleteScope = iota
	DeleteScopeOwn
	DeleteScopeAny
)

type authorizerGrantKey struct{}
type deleteScopeKey struct{}

type authorizerGrant struct {
	kind        ScopeGrantKind
	workspaceID string
}

type deleteScopeGrant struct {
	workspaceID string
	scope       DeleteScope
}

// WithAuthorizerGrant attaches a transport-verified RBAC governance grant to ctx.
func WithAuthorizerGrant(ctx context.Context, kind ScopeGrantKind, workspaceID string) context.Context {
	return context.WithValue(ctx, authorizerGrantKey{}, authorizerGrant{
		kind:        kind,
		workspaceID: strings.TrimSpace(workspaceID),
	})
}

// HasAuthorizerGrant reports whether ctx carries a matching transport-verified grant.
func HasAuthorizerGrant(ctx context.Context, kind ScopeGrantKind, workspaceID string) bool {
	if ctx == nil {
		return false
	}
	grant, ok := ctx.Value(authorizerGrantKey{}).(authorizerGrant)
	if !ok || grant.kind != kind {
		return false
	}
	return grant.workspaceID == strings.TrimSpace(workspaceID)
}

// WithDeleteScope attaches a transport-verified delete scope (own vs any) to ctx.
func WithDeleteScope(ctx context.Context, workspaceID string, scope DeleteScope) context.Context {
	return context.WithValue(ctx, deleteScopeKey{}, deleteScopeGrant{
		workspaceID: strings.TrimSpace(workspaceID),
		scope:       scope,
	})
}

// DeleteScopeFor returns the transport-verified delete scope matching workspaceID (or global "").
func DeleteScopeFor(ctx context.Context, workspaceID string) DeleteScope {
	if ctx == nil {
		return DeleteScopeNone
	}
	grant, ok := ctx.Value(deleteScopeKey{}).(deleteScopeGrant)
	if !ok || grant.scope == DeleteScopeNone {
		return DeleteScopeNone
	}
	wsID := strings.TrimSpace(workspaceID)
	if grant.workspaceID != "" && grant.workspaceID != wsID {
		return DeleteScopeNone
	}
	return grant.scope
}

// CanMaintainResourceContext enforces transport-verified delete_own/delete_any scopes
// when present on ctx, falling back to Principal.CanMaintainResource for direct calls.
func CanMaintainResourceContext(ctx context.Context, principal Principal, workspaceID, authorUserID string) bool {
	if principal.SubjectID == "" {
		return false
	}
	switch DeleteScopeFor(ctx, workspaceID) {
	case DeleteScopeAny:
		return true
	case DeleteScopeOwn:
		return isSelfAuthored(authorUserID, principal.SubjectID)
	default:
		return principal.CanMaintainResource(workspaceID, authorUserID)
	}
}
