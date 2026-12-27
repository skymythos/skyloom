package identitytest

import (
	"context"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func (r *unlockedMemoryRepository) WithTx(ctx context.Context, fn func(identity.Repository) error) error {
	return fn(r)
}
func (r *unlockedMemoryRepository) CountUsers(ctx context.Context) (int, error) {
	return len(r.users), ctx.Err()
}
func (r *unlockedMemoryRepository) CreateUser(ctx context.Context, u identity.User) error {
	return createUser(ctx, r.users, r.emails, u)
}
func (r *unlockedMemoryRepository) FindUserByID(ctx context.Context, id string) (identity.User, error) {
	return findUserByID(ctx, r.users, id)
}
func (r *unlockedMemoryRepository) FindUserByEmail(ctx context.Context, e string) (identity.User, error) {
	return findUserByEmail(ctx, r.users, r.emails, e)
}
func (r *unlockedMemoryRepository) ListUsers(ctx context.Context) ([]identity.User, error) {
	return listUsers(ctx, r.users)
}
func (r *unlockedMemoryRepository) SaveUser(ctx context.Context, value identity.User, expected uint64) (identity.User, error) {
	return saveUser(ctx, r.users, value, expected)
}
func (r *unlockedMemoryRepository) RevokeUserAccess(ctx context.Context, userID string, at time.Time) error {
	return revokeUserAccess(ctx, (*MemoryRepository)(r), userID, at)
}
func (r *unlockedMemoryRepository) GetAccountProfile(ctx context.Context, userID string) (identity.AccountProfile, error) {
	return getAccountProfile(ctx, r.users, r.accountProfiles, userID)
}
func (r *unlockedMemoryRepository) SaveAccountProfile(ctx context.Context, value identity.AccountProfile, expected uint64) (identity.AccountProfile, error) {
	return saveAccountProfile(ctx, r.users, r.accountProfiles, value, expected)
}
func (r *unlockedMemoryRepository) GetPersonalInstructions(ctx context.Context, userID string) (identity.PersonalInstructions, error) {
	return getPersonalInstructions(ctx, r.personalInstructions, userID)
}
func (r *unlockedMemoryRepository) SavePersonalInstructions(ctx context.Context, value identity.PersonalInstructions, expected uint64) (identity.PersonalInstructions, error) {
	return savePersonalInstructions(ctx, r.users, r.personalInstructions, r.personalInstructionVersions, value, expected)
}
func (r *unlockedMemoryRepository) ListPersonalInstructionVersions(ctx context.Context, userID string) ([]identity.PersonalInstructions, error) {
	return listPersonalInstructionVersions(ctx, r.personalInstructionVersions, userID)
}
func (r *unlockedMemoryRepository) CreateIdentityLink(ctx context.Context, link identity.IdentityLink) error {
	return createIdentityLink(ctx, r.users, &r.identityLinks, link)
}
func (r *unlockedMemoryRepository) FindIdentityLink(ctx context.Context, organizationID, connectionID, provider, externalTenantID, issuer, subject string) (identity.IdentityLink, error) {
	return findIdentityLink(ctx, r.identityLinks, organizationID, connectionID, provider, externalTenantID, issuer, subject)
}
func (r *unlockedMemoryRepository) FindActiveUserIdentityLink(ctx context.Context, organizationID, userID string) (identity.IdentityLink, error) {
	return findActiveUserIdentityLink(ctx, r.identityLinks, organizationID, userID)
}
func (r *unlockedMemoryRepository) FindActiveExternalIdentityLink(ctx context.Context, organizationID, provider, externalTenantID, issuer, subject string) (identity.IdentityLink, error) {
	return findActiveExternalIdentityLink(ctx, r.identityLinks, organizationID, provider, externalTenantID, issuer, subject)
}
func (r *unlockedMemoryRepository) FindActiveExternalIdentityLinkByUnionID(ctx context.Context, organizationID, provider, externalTenantID, unionID string) (identity.IdentityLink, error) {
	return findActiveExternalIdentityLinkByUnionID(ctx, r.identityLinks, organizationID, provider, externalTenantID, unionID)
}
func (r *unlockedMemoryRepository) FindActiveExternalIdentityLinkBySubject(ctx context.Context, organizationID, provider, externalTenantID, subject string) (identity.IdentityLink, error) {
	return findActiveExternalIdentityLinkBySubject(ctx, r.identityLinks, organizationID, provider, externalTenantID, subject)
}
func (r *unlockedMemoryRepository) UpdateIdentityLinkUnionID(ctx context.Context, organizationID, connectionID, provider, externalTenantID, issuer, subject, unionID string) error {
	return updateIdentityLinkUnionID(ctx, &r.identityLinks, organizationID, connectionID, provider, externalTenantID, issuer, subject, unionID)
}
func (r *unlockedMemoryRepository) DeactivateUserIdentityLinks(ctx context.Context, organizationID, userID string, at time.Time) (int, error) {
	return deactivateUserIdentityLinks(ctx, &r.identityLinks, organizationID, userID, at)
}
func (r *unlockedMemoryRepository) CountActiveIdentityLinks(ctx context.Context, organizationID, provider string) (int, error) {
	return countActiveIdentityLinks(ctx, r.identityLinks, organizationID, provider)
}
func (r *unlockedMemoryRepository) SetSystemAdmin(ctx context.Context, id string, v bool) error {
	return setAdmin(ctx, r.users, r.admins, id, v)
}
func (r *unlockedMemoryRepository) IsSystemAdmin(ctx context.Context, id string) (bool, error) {
	return isAdmin(ctx, r.users, r.admins, id)
}
func (r *unlockedMemoryRepository) CreateOrganization(ctx context.Context, org identity.Organization) error {
	return createOrganization(ctx, r.organizations, org)
}
func (r *unlockedMemoryRepository) FindOrganization(ctx context.Context, id string) (identity.Organization, error) {
	return findOrganization(ctx, r.organizations, id)
}
func (r *unlockedMemoryRepository) FindOrganizationBySlug(ctx context.Context, slug string) (identity.Organization, error) {
	return findOrganizationBySlug(ctx, r.organizations, slug)
}
func (r *unlockedMemoryRepository) ListOrganizations(ctx context.Context, userID string, all bool) ([]identity.Organization, error) {
	return listOrganizations(ctx, r.organizations, r.orgMemberships, userID, all)
}
func (r *unlockedMemoryRepository) CountOrganizationMembers(ctx context.Context, organizationID string) (int, error) {
	return countOrganizationMembers(ctx, r.users, r.organizations, r.orgMemberships, organizationID)
}
func (r *unlockedMemoryRepository) SaveOrganization(ctx context.Context, org identity.Organization, expected uint64) (identity.Organization, error) {
	return saveOrganization(ctx, r.organizations, org, expected)
}
func (r *unlockedMemoryRepository) UpsertOrganizationMembership(ctx context.Context, membership identity.OrganizationMembership) error {
	return upsertOrganizationMembership(ctx, r.users, r.organizations, r.orgMemberships, membership)
}
func (r *unlockedMemoryRepository) ListOrganizationMemberships(ctx context.Context, userID string) ([]identity.OrganizationMembership, error) {
	return listOrganizationMemberships(ctx, r.users, r.orgMemberships, userID)
}
func (r *unlockedMemoryRepository) CreateWorkspace(ctx context.Context, w identity.Workspace) error {
	return createWorkspace(ctx, r.workspaces, w)
}
func (r *unlockedMemoryRepository) FindWorkspace(ctx context.Context, id string) (identity.Workspace, error) {
	return findWorkspace(ctx, r.workspaces, id)
}
func (r *unlockedMemoryRepository) ListWorkspaces(ctx context.Context, organizationID string, all bool) ([]identity.Workspace, error) {
	return listWorkspaces(ctx, r.workspaces, organizationID, all)
}
func (r *unlockedMemoryRepository) SaveWorkspace(ctx context.Context, value identity.Workspace, expected uint64) (identity.Workspace, error) {
	return saveWorkspace(ctx, r.workspaces, value, expected)
}
func (r *unlockedMemoryRepository) UpsertMembership(ctx context.Context, m identity.Membership) error {
	return upsertMembership(ctx, r.users, r.workspaces, r.memberships, m)
}
func (r *unlockedMemoryRepository) ListMemberships(ctx context.Context, id string) ([]identity.Membership, error) {
	return listMemberships(ctx, r.users, r.workspaces, r.memberships, id)
}
func (r *unlockedMemoryRepository) ListWorkspaceMembers(ctx context.Context, workspaceID string) ([]identity.WorkspaceMemberView, error) {
	return listWorkspaceMembers(ctx, r.users, r.workspaces, r.memberships, workspaceID)
}
func (r *unlockedMemoryRepository) DeleteMembership(ctx context.Context, userID, workspaceID string) error {
	return deleteMembership(ctx, r.memberships, userID, workspaceID)
}
func (r *unlockedMemoryRepository) CreateInvitation(ctx context.Context, invitation identity.WorkspaceInvitation) error {
	return createInvitation(ctx, r.users, r.workspaces, r.invitations, invitation)
}
func (r *unlockedMemoryRepository) FindInvitationByTokenHash(ctx context.Context, hash []byte) (identity.WorkspaceInvitation, error) {
	return findInvitationByTokenHash(ctx, r.invitations, hash)
}
func (r *unlockedMemoryRepository) ListInvitations(ctx context.Context, workspaceID string) ([]identity.WorkspaceInvitation, error) {
	return listInvitations(ctx, r.workspaces, r.invitations, workspaceID)
}
func (r *unlockedMemoryRepository) AcceptInvitation(ctx context.Context, id string, at time.Time) error {
	return acceptInvitation(ctx, r.invitations, id, at)
}
func (r *unlockedMemoryRepository) RevokeInvitation(ctx context.Context, id, workspaceID string, at time.Time) error {
	return revokeInvitation(ctx, r.invitations, id, workspaceID, at)
}
func (r *unlockedMemoryRepository) CreateSession(ctx context.Context, s identity.Session) error {
	return createSession(ctx, r.users, r.sessions, s)
}
func (r *unlockedMemoryRepository) FindSessionByTokenHash(ctx context.Context, h []byte) (identity.Session, error) {
	return findSession(ctx, r.sessions, h)
}
func (r *unlockedMemoryRepository) TouchSession(ctx context.Context, id string, h []byte, s identity.Session) error {
	return touchSession(ctx, r.sessions, id, h, s)
}
func (r *unlockedMemoryRepository) RevokeSession(ctx context.Context, id string, h []byte) error {
	return revokeSession(ctx, r.sessions, id, h)
}

func (r *unlockedMemoryRepository) GetAccountOnboarding(ctx context.Context, userID string) (identity.AccountOnboarding, error) {
	return getAccountOnboarding(ctx, r.onboarding, userID)
}

func (r *unlockedMemoryRepository) SaveAccountOnboarding(ctx context.Context, value identity.AccountOnboarding, expected uint64) (identity.AccountOnboarding, error) {
	return saveAccountOnboarding(ctx, r.onboarding, value, expected)
}

func (r *unlockedMemoryRepository) FindUserIdentityLink(ctx context.Context, organization, provider, user string) (identity.IdentityLink, error) {
	if err := ctx.Err(); err != nil {
		return identity.IdentityLink{}, err
	}
	for _, link := range r.identityLinks {
		if link.OrganizationID == organization && link.Provider == provider && link.UserID == user && link.Status == "active" && link.DeactivatedAt == nil {
			return link, nil
		}
	}
	return identity.IdentityLink{}, identity.ErrNotFound
}
