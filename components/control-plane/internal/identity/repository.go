package identity

import (
	"context"
	"errors"
	"time"
)

var (
	ErrNotFound = errors.New("identity record not found")
	ErrConflict = errors.New("identity record conflicts with current state")
)

// Repository is deliberately row-oriented so the PostgreSQL implementation
// never needs to load or CAS an aggregate snapshot. WithTx is used for bootstrap
// and lifecycle changes that span users, roles, workspaces and memberships.
type Repository interface {
	WithTx(context.Context, func(Repository) error) error
	CountUsers(context.Context) (int, error)
	CreateUser(context.Context, User) error
	FindUserByID(context.Context, string) (User, error)
	// FindUserByEmail 忽略大小写且只返回未删除账号；墓碑仅通过原 UUID 查询。
	// 例如删除 a@example.com 后查询返回 ErrNotFound，重建后返回新 UUID。
	FindUserByEmail(context.Context, string) (User, error)
	ListUsers(context.Context) ([]User, error)
	SaveUser(context.Context, User, uint64) (User, error)
	RevokeUserAccess(context.Context, string, time.Time) error
	GetAccountOnboarding(context.Context, string) (AccountOnboarding, error)
	SaveAccountOnboarding(context.Context, AccountOnboarding, uint64) (AccountOnboarding, error)
	GetAccountProfile(context.Context, string) (AccountProfile, error)
	SaveAccountProfile(context.Context, AccountProfile, uint64) (AccountProfile, error)
	GetPersonalInstructions(context.Context, string) (PersonalInstructions, error)
	SavePersonalInstructions(context.Context, PersonalInstructions, uint64) (PersonalInstructions, error)
	ListPersonalInstructionVersions(context.Context, string) ([]PersonalInstructions, error)
	CreateIdentityLink(context.Context, IdentityLink) error
	FindIdentityLink(context.Context, string, string, string, string, string, string) (IdentityLink, error)
	FindUserIdentityLink(context.Context, string, string, string) (IdentityLink, error)
	FindActiveUserIdentityLink(context.Context, string, string) (IdentityLink, error)
	FindActiveExternalIdentityLink(context.Context, string, string, string, string, string) (IdentityLink, error)
	FindActiveExternalIdentityLinkByUnionID(context.Context, string, string, string, string) (IdentityLink, error)
	FindActiveExternalIdentityLinkBySubject(context.Context, string, string, string, string) (IdentityLink, error)
	UpdateIdentityLinkUnionID(context.Context, string, string, string, string, string, string, string) error
	DeactivateUserIdentityLinks(context.Context, string, string, time.Time) (int, error)
	CountActiveIdentityLinks(context.Context, string, string) (int, error)
	SetSystemAdmin(context.Context, string, bool) error
	IsSystemAdmin(context.Context, string) (bool, error)
	CreateOrganization(context.Context, Organization) error
	FindOrganization(context.Context, string) (Organization, error)
	FindOrganizationBySlug(context.Context, string) (Organization, error)
	ListOrganizations(context.Context, string, bool) ([]Organization, error)
	CountOrganizationMembers(context.Context, string) (int, error)
	SaveOrganization(context.Context, Organization, uint64) (Organization, error)
	UpsertOrganizationMembership(context.Context, OrganizationMembership) error
	ListOrganizationMemberships(context.Context, string) ([]OrganizationMembership, error)
	CreateWorkspace(context.Context, Workspace) error
	FindWorkspace(context.Context, string) (Workspace, error)
	ListWorkspaces(context.Context, string, bool) ([]Workspace, error)
	SaveWorkspace(context.Context, Workspace, uint64) (Workspace, error)
	UpsertMembership(context.Context, Membership) error
	ListMemberships(context.Context, string) ([]Membership, error)
	ListWorkspaceMembers(context.Context, string) ([]WorkspaceMemberView, error)
	DeleteMembership(context.Context, string, string) error
	CreateInvitation(context.Context, WorkspaceInvitation) error
	FindInvitationByTokenHash(context.Context, []byte) (WorkspaceInvitation, error)
	ListInvitations(context.Context, string) ([]WorkspaceInvitation, error)
	AcceptInvitation(context.Context, string, time.Time) error
	RevokeInvitation(context.Context, string, string, time.Time) error
	CreateSession(context.Context, Session) error
	FindSessionByTokenHash(context.Context, []byte) (Session, error)
	TouchSession(context.Context, string, []byte, Session) error
	RevokeSession(context.Context, string, []byte) error
}
