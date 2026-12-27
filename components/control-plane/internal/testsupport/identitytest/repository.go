package identitytest

import (
	"context"
	"maps"
	"sync"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type MemoryRepository struct {
	mu                          sync.RWMutex
	users                       map[string]identity.User
	onboarding                  map[string]identity.AccountOnboarding
	accountProfiles             map[string]identity.AccountProfile
	personalInstructions        map[string]identity.PersonalInstructions
	personalInstructionVersions map[string][]identity.PersonalInstructions
	emails                      map[string]string
	identityLinks               []identity.IdentityLink
	admins                      map[string]bool
	organizations               map[string]identity.Organization
	orgMemberships              map[string]identity.OrganizationMembership
	workspaces                  map[string]identity.Workspace
	memberships                 map[string]identity.Membership
	invitations                 map[string]identity.WorkspaceInvitation
	sessions                    map[string]identity.Session
}

func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{users: map[string]identity.User{}, onboarding: map[string]identity.AccountOnboarding{}, accountProfiles: map[string]identity.AccountProfile{}, personalInstructions: map[string]identity.PersonalInstructions{}, personalInstructionVersions: map[string][]identity.PersonalInstructions{}, emails: map[string]string{}, identityLinks: []identity.IdentityLink{}, admins: map[string]bool{}, organizations: map[string]identity.Organization{}, orgMemberships: map[string]identity.OrganizationMembership{}, workspaces: map[string]identity.Workspace{}, memberships: map[string]identity.Membership{}, invitations: map[string]identity.WorkspaceInvitation{}, sessions: map[string]identity.Session{}}
}

func (r *MemoryRepository) WithTx(ctx context.Context, fn func(identity.Repository) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	tx := r.cloneLocked()
	if err := fn((*unlockedMemoryRepository)(tx)); err != nil {
		return err
	}
	r.users, r.accountProfiles, r.personalInstructions, r.personalInstructionVersions, r.emails, r.identityLinks, r.admins, r.organizations, r.orgMemberships, r.workspaces, r.memberships, r.invitations, r.sessions = tx.users, tx.accountProfiles, tx.personalInstructions, tx.personalInstructionVersions, tx.emails, tx.identityLinks, tx.admins, tx.organizations, tx.orgMemberships, tx.workspaces, tx.memberships, tx.invitations, tx.sessions
	r.onboarding = tx.onboarding
	return nil
}

// unlockedMemoryRepository is only exposed to WithTx's callback while the
// parent lock is held. Its methods share the row logic without re-locking.
type unlockedMemoryRepository MemoryRepository

func (r *MemoryRepository) cloneIdentitiesLocked(t *MemoryRepository) {
	maps.Copy(t.onboarding, r.onboarding)
	maps.Copy(t.users, r.users)
	maps.Copy(t.accountProfiles, r.accountProfiles)
	maps.Copy(t.personalInstructions, r.personalInstructions)
	for k, v := range r.personalInstructionVersions {
		t.personalInstructionVersions[k] = append([]identity.PersonalInstructions(nil), v...)
	}
	maps.Copy(t.emails, r.emails)
	for _, v := range r.identityLinks {
		if v.DeactivatedAt != nil {
			ts := *v.DeactivatedAt
			v.DeactivatedAt = &ts
		}
		t.identityLinks = append(t.identityLinks, v)
	}
}

func (r *MemoryRepository) cloneLocked() *MemoryRepository {
	t := NewMemoryRepository()
	r.cloneIdentitiesLocked(t)
	maps.Copy(t.admins, r.admins)
	maps.Copy(t.organizations, r.organizations)
	maps.Copy(t.orgMemberships, r.orgMemberships)
	maps.Copy(t.workspaces, r.workspaces)
	maps.Copy(t.memberships, r.memberships)
	for k, v := range r.invitations {
		v.TokenHash = append([]byte(nil), v.TokenHash...)
		t.invitations[k] = v
	}
	for k, v := range r.sessions {
		v.TokenHash = append([]byte(nil), v.TokenHash...)
		t.sessions[k] = v
	}
	return t
}

func (r *MemoryRepository) CountUsers(ctx context.Context) (int, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.users), ctx.Err()
}
func (r *MemoryRepository) CreateUser(ctx context.Context, u identity.User) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return createUser(ctx, r.users, r.emails, u)
}
func (r *MemoryRepository) FindUserByID(ctx context.Context, id string) (identity.User, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return findUserByID(ctx, r.users, id)
}
func (r *MemoryRepository) FindUserByEmail(ctx context.Context, email string) (identity.User, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return findUserByEmail(ctx, r.users, r.emails, email)
}
func (r *MemoryRepository) ListUsers(ctx context.Context) ([]identity.User, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return listUsers(ctx, r.users)
}
func (r *MemoryRepository) SaveUser(ctx context.Context, value identity.User, expected uint64) (identity.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return saveUser(ctx, r.users, value, expected)
}
func (r *MemoryRepository) RevokeUserAccess(ctx context.Context, userID string, at time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return revokeUserAccess(ctx, r, userID, at)
}
func (r *MemoryRepository) GetAccountProfile(ctx context.Context, userID string) (identity.AccountProfile, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return getAccountProfile(ctx, r.users, r.accountProfiles, userID)
}
func (r *MemoryRepository) SaveAccountProfile(ctx context.Context, value identity.AccountProfile, expected uint64) (identity.AccountProfile, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return saveAccountProfile(ctx, r.users, r.accountProfiles, value, expected)
}
func (r *MemoryRepository) GetPersonalInstructions(ctx context.Context, userID string) (identity.PersonalInstructions, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return getPersonalInstructions(ctx, r.personalInstructions, userID)
}
func (r *MemoryRepository) SavePersonalInstructions(ctx context.Context, value identity.PersonalInstructions, expected uint64) (identity.PersonalInstructions, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return savePersonalInstructions(ctx, r.users, r.personalInstructions, r.personalInstructionVersions, value, expected)
}
func (r *MemoryRepository) ListPersonalInstructionVersions(ctx context.Context, userID string) ([]identity.PersonalInstructions, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return listPersonalInstructionVersions(ctx, r.personalInstructionVersions, userID)
}
func (r *MemoryRepository) CreateIdentityLink(ctx context.Context, link identity.IdentityLink) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return createIdentityLink(ctx, r.users, &r.identityLinks, link)
}
func (r *MemoryRepository) FindIdentityLink(ctx context.Context, organizationID, connectionID, provider, externalTenantID, issuer, subject string) (identity.IdentityLink, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return findIdentityLink(ctx, r.identityLinks, organizationID, connectionID, provider, externalTenantID, issuer, subject)
}
func (r *MemoryRepository) FindActiveUserIdentityLink(ctx context.Context, organizationID, userID string) (identity.IdentityLink, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return findActiveUserIdentityLink(ctx, r.identityLinks, organizationID, userID)
}
func (r *MemoryRepository) FindActiveExternalIdentityLink(ctx context.Context, organizationID, provider, externalTenantID, issuer, subject string) (identity.IdentityLink, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return findActiveExternalIdentityLink(ctx, r.identityLinks, organizationID, provider, externalTenantID, issuer, subject)
}
func (r *MemoryRepository) FindActiveExternalIdentityLinkByUnionID(ctx context.Context, organizationID, provider, externalTenantID, unionID string) (identity.IdentityLink, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return findActiveExternalIdentityLinkByUnionID(ctx, r.identityLinks, organizationID, provider, externalTenantID, unionID)
}
func (r *MemoryRepository) FindActiveExternalIdentityLinkBySubject(ctx context.Context, organizationID, provider, externalTenantID, subject string) (identity.IdentityLink, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return findActiveExternalIdentityLinkBySubject(ctx, r.identityLinks, organizationID, provider, externalTenantID, subject)
}
func (r *MemoryRepository) UpdateIdentityLinkUnionID(ctx context.Context, organizationID, connectionID, provider, externalTenantID, issuer, subject, unionID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return updateIdentityLinkUnionID(ctx, &r.identityLinks, organizationID, connectionID, provider, externalTenantID, issuer, subject, unionID)
}
func (r *MemoryRepository) DeactivateUserIdentityLinks(ctx context.Context, organizationID, userID string, at time.Time) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return deactivateUserIdentityLinks(ctx, &r.identityLinks, organizationID, userID, at)
}
func (r *MemoryRepository) CountActiveIdentityLinks(ctx context.Context, organizationID, provider string) (int, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return countActiveIdentityLinks(ctx, r.identityLinks, organizationID, provider)
}
func (r *MemoryRepository) SetSystemAdmin(ctx context.Context, id string, v bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return setAdmin(ctx, r.users, r.admins, id, v)
}
func (r *MemoryRepository) IsSystemAdmin(ctx context.Context, id string) (bool, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return isAdmin(ctx, r.users, r.admins, id)
}
func (r *MemoryRepository) CreateOrganization(ctx context.Context, org identity.Organization) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return createOrganization(ctx, r.organizations, org)
}
func (r *MemoryRepository) FindOrganization(ctx context.Context, id string) (identity.Organization, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return findOrganization(ctx, r.organizations, id)
}
func (r *MemoryRepository) FindOrganizationBySlug(ctx context.Context, slug string) (identity.Organization, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return findOrganizationBySlug(ctx, r.organizations, slug)
}
func (r *MemoryRepository) ListOrganizations(ctx context.Context, userID string, all bool) ([]identity.Organization, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return listOrganizations(ctx, r.organizations, r.orgMemberships, userID, all)
}
func (r *MemoryRepository) CountOrganizationMembers(ctx context.Context, organizationID string) (int, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return countOrganizationMembers(ctx, r.users, r.organizations, r.orgMemberships, organizationID)
}
func (r *MemoryRepository) SaveOrganization(ctx context.Context, org identity.Organization, expected uint64) (identity.Organization, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return saveOrganization(ctx, r.organizations, org, expected)
}
func (r *MemoryRepository) UpsertOrganizationMembership(ctx context.Context, membership identity.OrganizationMembership) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return upsertOrganizationMembership(ctx, r.users, r.organizations, r.orgMemberships, membership)
}
func (r *MemoryRepository) ListOrganizationMemberships(ctx context.Context, userID string) ([]identity.OrganizationMembership, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return listOrganizationMemberships(ctx, r.users, r.orgMemberships, userID)
}
func (r *MemoryRepository) CreateWorkspace(ctx context.Context, w identity.Workspace) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return createWorkspace(ctx, r.workspaces, w)
}
func (r *MemoryRepository) FindWorkspace(ctx context.Context, id string) (identity.Workspace, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return findWorkspace(ctx, r.workspaces, id)
}
func (r *MemoryRepository) ListWorkspaces(ctx context.Context, organizationID string, all bool) ([]identity.Workspace, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return listWorkspaces(ctx, r.workspaces, organizationID, all)
}
func (r *MemoryRepository) SaveWorkspace(ctx context.Context, value identity.Workspace, expected uint64) (identity.Workspace, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return saveWorkspace(ctx, r.workspaces, value, expected)
}
func (r *MemoryRepository) UpsertMembership(ctx context.Context, m identity.Membership) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return upsertMembership(ctx, r.users, r.workspaces, r.memberships, m)
}
func (r *MemoryRepository) ListMemberships(ctx context.Context, id string) ([]identity.Membership, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return listMemberships(ctx, r.users, r.workspaces, r.memberships, id)
}
func (r *MemoryRepository) ListWorkspaceMembers(ctx context.Context, workspaceID string) ([]identity.WorkspaceMemberView, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return listWorkspaceMembers(ctx, r.users, r.workspaces, r.memberships, workspaceID)
}
func (r *MemoryRepository) DeleteMembership(ctx context.Context, userID, workspaceID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return deleteMembership(ctx, r.memberships, userID, workspaceID)
}
func (r *MemoryRepository) CreateInvitation(ctx context.Context, invitation identity.WorkspaceInvitation) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return createInvitation(ctx, r.users, r.workspaces, r.invitations, invitation)
}
func (r *MemoryRepository) FindInvitationByTokenHash(ctx context.Context, hash []byte) (identity.WorkspaceInvitation, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return findInvitationByTokenHash(ctx, r.invitations, hash)
}
func (r *MemoryRepository) ListInvitations(ctx context.Context, workspaceID string) ([]identity.WorkspaceInvitation, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return listInvitations(ctx, r.workspaces, r.invitations, workspaceID)
}
func (r *MemoryRepository) AcceptInvitation(ctx context.Context, id string, at time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return acceptInvitation(ctx, r.invitations, id, at)
}
func (r *MemoryRepository) RevokeInvitation(ctx context.Context, id, workspaceID string, at time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return revokeInvitation(ctx, r.invitations, id, workspaceID, at)
}
func (r *MemoryRepository) CreateSession(ctx context.Context, s identity.Session) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return createSession(ctx, r.users, r.sessions, s)
}
func (r *MemoryRepository) FindSessionByTokenHash(ctx context.Context, h []byte) (identity.Session, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return findSession(ctx, r.sessions, h)
}
func (r *MemoryRepository) TouchSession(ctx context.Context, id string, h []byte, s identity.Session) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return touchSession(ctx, r.sessions, id, h, s)
}
func (r *MemoryRepository) RevokeSession(ctx context.Context, id string, h []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return revokeSession(ctx, r.sessions, id, h)
}

// GetAccountOnboarding 读取指定账户的流程偏好。
func (r *MemoryRepository) GetAccountOnboarding(ctx context.Context, userID string) (identity.AccountOnboarding, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return getAccountOnboarding(ctx, r.onboarding, userID)
}

// SaveAccountOnboarding 在同一锁中校验 CAS 并保存，不修改账户资料。
func (r *MemoryRepository) SaveAccountOnboarding(ctx context.Context, value identity.AccountOnboarding, expected uint64) (identity.AccountOnboarding, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return saveAccountOnboarding(ctx, r.onboarding, value, expected)
}

// FindUserIdentityLink 读取内存仓库中的有效企业身份。
func (r *MemoryRepository) FindUserIdentityLink(ctx context.Context, organization, provider, user string) (identity.IdentityLink, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return (&unlockedMemoryRepository{identityLinks: r.identityLinks}).FindUserIdentityLink(ctx, organization, provider, user)
}

func (r *MemoryRepository) SessionCount() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.sessions)
}

func (r *MemoryRepository) ClearSessions() {
	r.mu.Lock()
	defer r.mu.Unlock()
	clear(r.sessions)
}

func (r *MemoryRepository) MutateSessionsForTest(fn func(identity.Session) identity.Session) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, s := range r.sessions {
		r.sessions[k] = fn(s)
	}
}

func (r *MemoryRepository) DeleteUserForTest(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.users, id)
}

func (r *MemoryRepository) MutateUserForTest(id string, fn func(identity.User) identity.User) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if u, ok := r.users[id]; ok {
		r.users[id] = fn(u)
	}
}
