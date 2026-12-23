package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"strings"
	"time"
)

var (
	ErrForbidden          = errors.New("identity operation forbidden")
	ErrInvalid            = errors.New("invalid identity operation")
	ErrLastWorkspaceAdmin = errors.New("workspace must retain an administrator")
)

type WorkspaceAccess struct {
	Members     []WorkspaceMemberView `json:"members"`
	Invitations []WorkspaceInvitation `json:"invitations"`
}

type InvitationResult struct {
	Invitation WorkspaceInvitation `json:"invitation"`
	Token      string              `json:"token"`
}

type WorkspaceCandidate struct {
	UserID      string     `json:"userId"`
	Email       string     `json:"email"`
	DisplayName string     `json:"displayName"`
	Status      UserStatus `json:"status"`
}

// WorkspaceMemberCreationResult contains the newly provisioned member and the
// only plaintext copy of its server-generated initial password.
type WorkspaceMemberCreationResult struct {
	Member          WorkspaceMemberView `json:"member"`
	InitialPassword string              `json:"initialPassword"`
}

type InvitationPreview struct {
	WorkspaceID string        `json:"workspaceId"`
	Email       string        `json:"email"`
	Role        WorkspaceRole `json:"role"`
	ExpiresAt   time.Time     `json:"expiresAt"`
}

func (s *Service) ListWorkspaceAccess(ctx context.Context, principal Principal, workspaceID string) (WorkspaceAccess, error) {
	if !canReadWorkspaceMembers(ctx, principal, workspaceID) {
		return WorkspaceAccess{}, ErrForbidden
	}
	members, err := s.repository.ListWorkspaceMembers(ctx, workspaceID)
	if err != nil {
		return WorkspaceAccess{}, err
	}
	invitations, err := s.repository.ListInvitations(ctx, workspaceID)
	if err != nil {
		return WorkspaceAccess{}, err
	}
	now := s.now().UTC()
	pending := make([]WorkspaceInvitation, 0, len(invitations))
	for _, invitation := range invitations {
		if invitation.AcceptedAt == nil && invitation.RevokedAt == nil && now.Before(invitation.ExpiresAt) {
			invitation.TokenHash = nil
			pending = append(pending, invitation)
		}
	}
	return WorkspaceAccess{Members: members, Invitations: pending}, nil
}

func (s *Service) InviteWorkspaceMember(ctx context.Context, principal Principal, workspaceID, email string, role WorkspaceRole) (InvitationResult, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if !canManageWorkspaceMembers(ctx, principal, workspaceID) {
		return InvitationResult{}, ErrForbidden
	}
	if !validEmail(email) || !validWorkspaceRole(role) {
		return InvitationResult{}, ErrInvalid
	}
	members, err := s.repository.ListWorkspaceMembers(ctx, workspaceID)
	if err != nil {
		return InvitationResult{}, err
	}
	for _, member := range members {
		if strings.EqualFold(member.Email, email) {
			return InvitationResult{}, ErrConflict
		}
	}
	raw := make([]byte, 32)
	if _, err = rand.Read(raw); err != nil {
		return InvitationResult{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	hash := sha256.Sum256([]byte(token))
	id, err := newUUID()
	if err != nil {
		return InvitationResult{}, err
	}
	now := s.now().UTC()
	invitation := WorkspaceInvitation{ID: id, WorkspaceID: workspaceID, Email: email, Role: role, InvitedBy: principal.SubjectID, TokenHash: hash[:], CreatedAt: now, ExpiresAt: now.Add(7 * 24 * time.Hour)}
	err = s.repository.WithTx(ctx, func(repo Repository) error {
		current, listErr := repo.ListInvitations(ctx, workspaceID)
		if listErr != nil {
			return listErr
		}
		for _, candidate := range current {
			if strings.EqualFold(candidate.Email, email) && candidate.AcceptedAt == nil && candidate.RevokedAt == nil && now.Before(candidate.ExpiresAt) {
				if revokeErr := repo.RevokeInvitation(ctx, candidate.ID, workspaceID, now); revokeErr != nil {
					return revokeErr
				}
			}
		}
		return repo.CreateInvitation(ctx, invitation)
	})
	if err != nil {
		return InvitationResult{}, err
	}
	invitation.TokenHash = nil
	return InvitationResult{Invitation: invitation, Token: token}, nil
}

// CreateWorkspaceMember provisions a new human account and grants Workspace
// access atomically. Existing accounts are rejected so this operation can
// never become an implicit password-reset path.
func (s *Service) CreateWorkspaceMember(ctx context.Context, principal Principal, workspaceID, email, displayName string, role WorkspaceRole) (WorkspaceMemberCreationResult, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	displayName = strings.TrimSpace(displayName)
	if !canManageWorkspaceMembers(ctx, principal, workspaceID) {
		return WorkspaceMemberCreationResult{}, ErrForbidden
	}
	if !validEmail(email) || displayName == "" || len(displayName) > 128 || !validWorkspaceRole(role) {
		return WorkspaceMemberCreationResult{}, ErrInvalid
	}
	rawPassword := make([]byte, 32)
	if _, err := rand.Read(rawPassword); err != nil {
		return WorkspaceMemberCreationResult{}, err
	}
	initialPassword := base64.RawURLEncoding.EncodeToString(rawPassword)
	passwordHash, err := hashPassword(initialPassword)
	if err != nil {
		return WorkspaceMemberCreationResult{}, err
	}
	userID, err := newUUID()
	if err != nil {
		return WorkspaceMemberCreationResult{}, err
	}
	now := s.now().UTC()
	user := User{ID: userID, Email: email, DisplayName: displayName, Status: UserActive, Kind: UserKindHuman, PasswordHash: passwordHash, CreatedAt: now, UpdatedAt: now}
	var member WorkspaceMemberView
	err = s.repository.WithTx(ctx, func(repo Repository) error {
		workspace, findWorkspaceErr := repo.FindWorkspace(ctx, workspaceID)
		if findWorkspaceErr != nil {
			return findWorkspaceErr
		}
		if _, findUserErr := repo.FindUserByEmail(ctx, email); findUserErr == nil {
			return ErrConflict
		} else if !errors.Is(findUserErr, ErrNotFound) {
			return findUserErr
		}
		if createErr := repo.CreateUser(ctx, user); createErr != nil {
			return createErr
		}
		if membershipErr := repo.UpsertOrganizationMembership(ctx, OrganizationMembership{OrganizationID: workspace.OrganizationID, UserID: user.ID, Role: OrganizationMember, CreatedAt: now}); membershipErr != nil {
			return membershipErr
		}
		if membershipErr := repo.UpsertMembership(ctx, Membership{UserID: user.ID, WorkspaceID: workspace.ID, OrganizationID: workspace.OrganizationID, Role: role, CreatedAt: now}); membershipErr != nil {
			return membershipErr
		}
		member = WorkspaceMemberView{UserID: user.ID, Email: user.Email, DisplayName: user.DisplayName, Status: user.Status, Kind: user.KindOrHuman(), Role: role, JoinedAt: now}
		return nil
	})
	if err != nil {
		return WorkspaceMemberCreationResult{}, err
	}
	return WorkspaceMemberCreationResult{Member: member, InitialPassword: initialPassword}, nil
}

// ListWorkspaceCandidates returns the human account directory to an authorized Workspace manager.
// Platform roles and other Workspace memberships are deliberately omitted.
func (s *Service) ListWorkspaceCandidates(ctx context.Context, principal Principal, workspaceID string) ([]WorkspaceCandidate, error) {
	if !canReadWorkspaceMembers(ctx, principal, workspaceID) {
		return nil, ErrForbidden
	}
	workspace, err := s.repository.FindWorkspace(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	users, err := s.repository.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]WorkspaceCandidate, 0, len(users))
	for _, user := range users {
		if user.IsService() || user.Status != UserActive {
			continue
		}
		if !principal.CanGovernTeam() {
			memberships, err := s.repository.ListOrganizationMemberships(ctx, user.ID)
			if err != nil {
				return nil, err
			}
			inOrganization := false
			for _, membership := range memberships {
				if membership.OrganizationID == workspace.OrganizationID {
					inOrganization = true
					break
				}
			}
			if !inOrganization {
				continue
			}
		}
		result = append(result, WorkspaceCandidate{UserID: user.ID, Email: user.Email, DisplayName: user.DisplayName, Status: user.Status})
	}
	return result, nil
}

// AddExistingWorkspaceMember grants a current human account access without changing its credentials.
// The transaction rejects duplicate grants and preserves an existing organization administrator role.
func (s *Service) AddExistingWorkspaceMember(ctx context.Context, principal Principal, workspaceID, userID string, role WorkspaceRole) (WorkspaceMemberView, error) {
	if !canManageWorkspaceMembers(ctx, principal, workspaceID) {
		return WorkspaceMemberView{}, ErrForbidden
	}
	if strings.TrimSpace(userID) == "" || !validWorkspaceRole(role) {
		return WorkspaceMemberView{}, ErrInvalid
	}
	now := s.now().UTC()
	var member WorkspaceMemberView
	err := s.repository.WithTx(ctx, func(repo Repository) error {
		workspace, err := repo.FindWorkspace(ctx, workspaceID)
		if err != nil {
			return err
		}
		allowed, err := canManageWorkspaceCurrent(ctx, repo, principal.SubjectID, workspaceID)
		if err != nil {
			return err
		}
		if !allowed && !HasAuthorizerGrant(ctx, GrantWorkspaceMembersManage, workspaceID) {
			return ErrForbidden
		}
		govern, err := canGovernTeamCurrent(ctx, repo, principal.SubjectID)
		if err != nil {
			return err
		}
		user, err := repo.FindUserByID(ctx, userID)
		if err != nil {
			return err
		}
		if user.IsService() {
			return ErrServiceUserManagedByAgentCowork
		}
		if user.Status != UserActive {
			return ErrInvalid
		}
		memberships, err := repo.ListMemberships(ctx, userID)
		if err != nil {
			return err
		}
		for _, existing := range memberships {
			if existing.WorkspaceID == workspaceID {
				return ErrConflict
			}
		}
		organizations, err := repo.ListOrganizationMemberships(ctx, userID)
		if err != nil {
			return err
		}
		joined := false
		for _, existing := range organizations {
			if existing.OrganizationID == workspace.OrganizationID {
				joined = true
				break
			}
		}
		if !joined && !govern {
			return ErrForbidden
		}
		if !joined {
			if err := repo.UpsertOrganizationMembership(ctx, OrganizationMembership{OrganizationID: workspace.OrganizationID, UserID: userID, Role: OrganizationMember, CreatedAt: now}); err != nil {
				return err
			}
		}
		if err := repo.UpsertMembership(ctx, Membership{UserID: userID, WorkspaceID: workspaceID, OrganizationID: workspace.OrganizationID, Role: role, CreatedAt: now}); err != nil {
			return err
		}
		member = WorkspaceMemberView{UserID: user.ID, Email: user.Email, DisplayName: user.DisplayName, Status: user.Status, Kind: user.KindOrHuman(), Role: role, JoinedAt: now}
		return nil
	})
	return member, err
}

func canManageWorkspaceCurrent(ctx context.Context, repo Repository, actorID, workspaceID string) (bool, error) {
	govern, err := canGovernTeamCurrent(ctx, repo, actorID)
	if err != nil || govern {
		return govern, err
	}
	actor, err := repo.FindUserByID(ctx, actorID)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if actor.Status != UserActive || actor.IsService() {
		return false, nil
	}
	memberships, err := repo.ListMemberships(ctx, actorID)
	if err != nil {
		return false, err
	}
	for _, membership := range memberships {
		if membership.WorkspaceID == workspaceID && membership.Role == WorkspaceAdmin {
			return true, nil
		}
	}
	return false, nil
}

func (s *Service) UpdateWorkspaceMember(ctx context.Context, principal Principal, workspaceID, userID string, role WorkspaceRole) error {
	if !canManageWorkspaceMembers(ctx, principal, workspaceID) {
		return ErrForbidden
	}
	if !validWorkspaceRole(role) {
		return ErrInvalid
	}
	members, err := s.repository.ListWorkspaceMembers(ctx, workspaceID)
	if err != nil {
		return err
	}
	var target *WorkspaceMemberView
	adminCount := 0
	for index := range members {
		if members[index].Role == WorkspaceAdmin {
			adminCount++
		}
		if members[index].UserID == userID {
			target = &members[index]
		}
	}
	if target == nil {
		return ErrNotFound
	}
	if target.Kind == UserKindService {
		return ErrServiceUserManagedByAgentCowork
	}
	if target.Role == WorkspaceAdmin && role != WorkspaceAdmin && adminCount == 1 {
		return ErrLastWorkspaceAdmin
	}
	return s.repository.UpsertMembership(ctx, Membership{UserID: userID, WorkspaceID: workspaceID, Role: role, CreatedAt: target.JoinedAt})
}

func (s *Service) RemoveWorkspaceMember(ctx context.Context, principal Principal, workspaceID, userID string) error {
	if !canManageWorkspaceMembers(ctx, principal, workspaceID) {
		return ErrForbidden
	}
	members, err := s.repository.ListWorkspaceMembers(ctx, workspaceID)
	if err != nil {
		return err
	}
	adminCount := 0
	var target *WorkspaceMemberView
	for index := range members {
		if members[index].Role == WorkspaceAdmin {
			adminCount++
		}
		if members[index].UserID == userID {
			target = &members[index]
		}
	}
	if target == nil {
		return ErrNotFound
	}
	if target.Kind == UserKindService {
		return ErrServiceUserManagedByAgentCowork
	}
	if target.Role == WorkspaceAdmin && adminCount == 1 {
		return ErrLastWorkspaceAdmin
	}
	if err = s.repository.DeleteMembership(ctx, userID, workspaceID); err != nil {
		return err
	}
	if s.memberRemovedCleaner != nil {
		if cleanErr := s.memberRemovedCleaner(ctx, workspaceID, userID); cleanErr != nil {
			slog.WarnContext(ctx, "cleanup workspace member role bindings failed", "workspace_id", workspaceID, "user_id", userID, "error", cleanErr)
		}
	}
	return nil
}

func canManageWorkspace(principal Principal, workspaceID string) bool {
	return principal.CanManageWorkspace(workspaceID)
}

func canReadWorkspaceMembers(ctx context.Context, principal Principal, workspaceID string) bool {
	return canManageWorkspace(principal, workspaceID) ||
		HasAuthorizerGrant(ctx, GrantWorkspaceMembersRead, workspaceID) ||
		HasAuthorizerGrant(ctx, GrantWorkspaceMembersManage, workspaceID)
}

func canManageWorkspaceMembers(ctx context.Context, principal Principal, workspaceID string) bool {
	return canManageWorkspace(principal, workspaceID) || HasAuthorizerGrant(ctx, GrantWorkspaceMembersManage, workspaceID)
}

func validWorkspaceRole(role WorkspaceRole) bool {
	return role == WorkspaceAdmin || role == WorkspaceMember || role == WorkspaceViewer
}
