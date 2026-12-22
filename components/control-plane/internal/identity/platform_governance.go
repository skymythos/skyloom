package identity

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"sort"
	"strings"
)

type PlatformAccountCreationResult struct {
	User PlatformUserView `json:"user"`
}

// CreatePlatformAccount creates a login account without implicitly granting Workspace access.
// The caller retains the initial password through uncertain responses; only its hash is stored.
func (s *Service) CreatePlatformAccount(ctx context.Context, actor Principal, email, displayName string, role PlatformRole, initialPassword string) (PlatformAccountCreationResult, error) {
	if !actor.CanGovernTeam() && !HasAuthorizerGrant(ctx, GrantPlatformUsersManage, "") {
		return PlatformAccountCreationResult{}, ErrForbidden
	}
	email, displayName = strings.ToLower(strings.TrimSpace(email)), strings.TrimSpace(displayName)
	rawPassword, decodeErr := base64.RawURLEncoding.DecodeString(initialPassword)
	if !validEmail(email) || displayName == "" || len(displayName) > 128 || !validPlatformRole(role) || decodeErr != nil || len(rawPassword) != 32 {
		return PlatformAccountCreationResult{}, ErrInvalid
	}
	hash, err := hashPassword(initialPassword)
	if err != nil {
		return PlatformAccountCreationResult{}, err
	}
	id, err := newUUID()
	if err != nil {
		return PlatformAccountCreationResult{}, err
	}
	now := s.now().UTC()
	user := User{ID: id, Email: email, DisplayName: displayName, Status: UserActive, Kind: UserKindHuman, PasswordHash: hash, CreatedAt: now, UpdatedAt: now}
	err = s.repository.WithTx(ctx, func(repo Repository) error {
		allowed, err := canGovernTeamCurrent(ctx, repo, actor.SubjectID)
		if err != nil {
			return err
		}
		if !allowed {
			return ErrForbidden
		}
		if _, findErr := repo.FindUserByEmail(ctx, email); findErr == nil {
			return ErrConflict
		} else if !errors.Is(findErr, ErrNotFound) {
			return findErr
		}
		if err := repo.CreateUser(ctx, user); err != nil {
			return err
		}
		return repo.UpsertOrganizationMembership(ctx, OrganizationMembership{OrganizationID: DefaultOrganizationID, UserID: id, Role: role, CreatedAt: now})
	})
	if err != nil {
		return PlatformAccountCreationResult{}, err
	}
	return PlatformAccountCreationResult{User: PlatformUserView{UserID: id, Email: email, DisplayName: displayName, Status: UserActive, Kind: UserKindHuman, PlatformRole: role, WorkspaceMemberships: []PlatformWorkspaceMembership{}}}, nil
}

func canGovernTeamCurrent(ctx context.Context, repo Repository, actorID string) (bool, error) {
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
	admin, err := repo.IsSystemAdmin(ctx, actorID)
	if err != nil {
		return false, err
	}
	if admin {
		return true, nil
	}
	memberships, err := repo.ListOrganizationMemberships(ctx, actorID)
	if err != nil {
		return false, err
	}
	for _, membership := range memberships {
		if membership.OrganizationID == DefaultOrganizationID && membership.Role == PlatformRoleAdmin {
			return true, nil
		}
	}
	return false, nil
}

// PlatformWorkspaceMembership 是全局成员列表中的工作区角色、默认标记和当前名称。
type PlatformWorkspaceMembership struct {
	WorkspaceID     string        `json:"workspaceId"`
	WorkspaceName   string        `json:"workspaceName,omitempty"`
	WorkspacePublic bool          `json:"workspacePublic,omitempty"`
	Role            WorkspaceRole `json:"role"`
}

type PlatformUserView struct {
	UserID               string                        `json:"userId"`
	Email                string                        `json:"email"`
	DisplayName          string                        `json:"displayName"`
	Status               UserStatus                    `json:"status"`
	Kind                 UserKind                      `json:"kind"`
	PlatformRole         PlatformRole                  `json:"platformRole"`
	PlatformRoles        []AssignedRoleSummary         `json:"platformRoles,omitempty"`
	PlatformRoleIDs      []string                      `json:"platformRoleIds,omitempty"`
	WorkspaceMemberships []PlatformWorkspaceMembership `json:"workspaceMemberships"`
}

func (s *Service) ListPlatformUsers(ctx context.Context, actor Principal) ([]PlatformUserView, error) {
	if !actor.CanGovernTeam() && !HasAuthorizerGrant(ctx, GrantPlatformUsersRead, "") {
		return nil, ErrForbidden
	}
	users, err := s.repository.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	workspaces, err := s.repository.ListWorkspaces(ctx, DefaultOrganizationID, false)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]Workspace, len(workspaces))
	for _, workspace := range workspaces {
		byID[workspace.ID] = workspace
	}
	result := make([]PlatformUserView, 0, len(users))
	for _, user := range users {
		if user.IsService() || user.Status == UserDeleted {
			continue
		}
		projection, projectionErr := dataPlaneIdentity(ctx, s.repository, user)
		if projectionErr != nil {
			return nil, projectionErr
		}
		result = append(result, PlatformUserView{
			UserID: projection.Subject, Email: projection.Email,
			DisplayName: projection.DisplayName, Status: projection.Status,
			Kind:                 user.KindOrHuman(),
			PlatformRole:         projection.PlatformRole,
			WorkspaceMemberships: platformWorkspaceMemberships(projection.WorkspaceMemberships, byID),
		})
	}
	sort.Slice(result, func(i, j int) bool {
		return strings.ToLower(result[i].Email) < strings.ToLower(result[j].Email)
	})
	return result, nil
}

func platformWorkspaceMemberships(memberships []DataPlaneWorkspaceMembership, workspaces map[string]Workspace) []PlatformWorkspaceMembership {
	result := make([]PlatformWorkspaceMembership, 0, len(memberships))
	for _, membership := range memberships {
		workspace := workspaces[membership.WorkspaceID]
		result = append(result, PlatformWorkspaceMembership{
			WorkspaceID:     membership.WorkspaceID,
			WorkspaceName:   workspace.Name,
			WorkspacePublic: workspace.Public,
			Role:            membership.Role,
		})
	}
	return result
}

// SetPlatformRole changes the installation-wide product role. Workspace roles
// remain independent and are not added, removed, or inferred here.
func (s *Service) SetPlatformRole(ctx context.Context, actor Principal, userID string, role PlatformRole) error {
	userID = strings.TrimSpace(userID)
	if !actor.CanGovernTeam() && !HasAuthorizerGrant(ctx, GrantPlatformUsersManage, "") {
		return ErrForbidden
	}
	if userID == "" || !validPlatformRole(role) || actor.SubjectID == userID && role != PlatformRoleAdmin {
		return ErrInvalid
	}
	now := s.now().UTC()
	return s.repository.WithTx(ctx, func(repository Repository) error {
		user, err := repository.FindUserByID(ctx, userID)
		if err != nil {
			return err
		}
		// A service user is a read-only machine identity of the retired Agent
		// Cowork assistant; its role and status are never edited here.
		if user.IsService() {
			return ErrServiceUserManagedByAgentCowork
		}
		if user.Status == UserDeleted {
			return ErrNotFound
		}
		memberships, err := repository.ListOrganizationMemberships(ctx, userID)
		if err != nil {
			return err
		}
		createdAt := now
		for _, membership := range memberships {
			if membership.OrganizationID == DefaultOrganizationID {
				createdAt = membership.CreatedAt
				break
			}
		}
		return repository.UpsertOrganizationMembership(ctx, OrganizationMembership{OrganizationID: DefaultOrganizationID, UserID: userID, Role: role, CreatedAt: createdAt})
	})
}

// SetUserStatus invalidates existing Fusion sessions on their next use because
// Authenticate always resolves the current User status before authorization.
func (s *Service) SetUserStatus(ctx context.Context, actor Principal, userID string, status UserStatus) error {
	userID = strings.TrimSpace(userID)
	if !actor.CanGovernTeam() && !HasAuthorizerGrant(ctx, GrantPlatformUsersManage, "") {
		return ErrForbidden
	}
	if userID == "" || !validUserStatus(status) || actor.SubjectID == userID && status != UserActive {
		return ErrInvalid
	}
	return s.repository.WithTx(ctx, func(repository Repository) error {
		user, err := repository.FindUserByID(ctx, userID)
		if err != nil {
			return err
		}
		if user.IsService() {
			return ErrServiceUserManagedByAgentCowork
		}
		if user.Status == UserDeleted {
			return ErrNotFound
		}
		if user.Status == status {
			return nil
		}
		user.Status = status
		user.UpdatedAt = s.now().UTC()
		_, err = repository.SaveUser(ctx, user, user.Revision)
		return err
	})
}

// DeleteUser 把人类账户转为不可复活的墓碑，并在同一事务中撤销其身份、会话和成员关系。
// 输入目标 ID 必须存在且不同于管理员；重复删除返回 nil，历史业务行仍引用原用户 ID。
func (s *Service) DeleteUser(ctx context.Context, actor Principal, userID string) error {
	userID = strings.TrimSpace(userID)
	hasGrant := HasAuthorizerGrant(ctx, GrantPlatformUsersManage, "")
	if !actor.CanGovernTeam() && !hasGrant {
		return ErrForbidden
	}
	if userID == "" || actor.SubjectID == userID {
		return ErrInvalid
	}
	err := s.repository.WithTx(ctx, func(repository Repository) error {
		// 请求 Principal 是快照；在写事务内重新核验管理员身份，避免并发降权后仍可删除。
		actorUser, err := repository.FindUserByID(ctx, actor.SubjectID)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return ErrForbidden
			}
			return err
		}
		if actorUser.Status != UserActive || actorUser.IsService() {
			return ErrForbidden
		}
		admin, err := repository.IsSystemAdmin(ctx, actor.SubjectID)
		if err != nil {
			return err
		}
		memberships, err := repository.ListOrganizationMemberships(ctx, actor.SubjectID)
		if err != nil {
			return err
		}
		canGovern := admin || hasGrant
		for _, membership := range memberships {
			canGovern = canGovern || membership.OrganizationID == DefaultOrganizationID && membership.Role == PlatformRoleAdmin
		}
		if !canGovern {
			return ErrForbidden
		}
		user, err := repository.FindUserByID(ctx, userID)
		if err != nil {
			return err
		}
		if user.IsService() {
			return ErrServiceUserManagedByAgentCowork
		}
		if user.Status == UserDeleted {
			return nil
		}
		now := s.now().UTC()
		user.Status, user.UpdatedAt, user.DeletedAt, user.DeletedBy = UserDeleted, now, &now, actor.SubjectID
		if _, err = repository.SaveUser(ctx, user, user.Revision); err != nil {
			return err
		}
		return repository.RevokeUserAccess(ctx, userID, now)
	})
	if err != nil {
		return err
	}
	if s.userDeletedCleaner != nil {
		if cleanErr := s.userDeletedCleaner(ctx, userID); cleanErr != nil {
			slog.WarnContext(ctx, "cleanup deleted user role bindings failed", "user_id", userID, "error", cleanErr)
		}
	}
	return nil
}

func validPlatformRole(role PlatformRole) bool {
	return role == PlatformRoleAdmin || role == PlatformRoleOperations || role == PlatformRoleMember
}

func validUserStatus(status UserStatus) bool {
	return status == UserActive || status == UserSuspended || status == UserDeactivated
}
