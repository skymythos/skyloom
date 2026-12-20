package identity

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
	"time"
)

type DataPlaneWorkspaceMembership struct {
	WorkspaceID string        `json:"workspaceId"`
	Role        WorkspaceRole `json:"role"`
}

// DataPlaneIdentity is the minimum password-free identity projection that a
// data plane needs for ownership, membership, authorization, and audit.
type DataPlaneIdentity struct {
	Subject              string                         `json:"subject"`
	Email                string                         `json:"email"`
	DisplayName          string                         `json:"displayName"`
	Status               UserStatus                     `json:"status"`
	PlatformRole         PlatformRole                   `json:"platformRole"`
	Revision             string                         `json:"revision"`
	WorkspaceMemberships []DataPlaneWorkspaceMembership `json:"workspaceMemberships"`
}

type DataPlaneOrganization struct {
	ID       string             `json:"id"`
	Name     string             `json:"name"`
	Status   OrganizationStatus `json:"status"`
	Revision uint64             `json:"revision"`
}

type DataPlaneWorkspace struct {
	ID       string `json:"id"`
	TenantID string `json:"tenantId"`
	Name     string `json:"name"`
	Status   string `json:"status"`
	Revision uint64 `json:"revision"`
}

type DataPlaneIdentitySnapshot struct {
	Issuer       string                `json:"issuer,omitempty"`
	Revision     string                `json:"revision"`
	GeneratedAt  time.Time             `json:"generatedAt"`
	Organization DataPlaneOrganization `json:"organization"`
	Workspaces   []DataPlaneWorkspace  `json:"workspaces"`
	Users        []DataPlaneIdentity   `json:"users"`
}

// VerifyPasswordForDataPlane verifies the live Fusion password authority
// without creating, reading, or extending a Fusion browser session.
func (s *Service) VerifyPasswordForDataPlane(ctx context.Context, identifier, password string) (DataPlaneIdentity, error) {
	identifier = strings.ToLower(strings.TrimSpace(identifier))
	user, err := s.repository.FindUserByEmail(ctx, identifier)
	if err != nil || user.Status != UserActive || user.IsService() || !verifyPassword(user.PasswordHash, password) {
		return DataPlaneIdentity{}, ErrAuthenticationFailed
	}
	return dataPlaneIdentity(ctx, s.repository, user)
}

// DataPlaneIdentitySnapshot returns one transactionally consistent full
// snapshot. Consumers reconcile deletions and downgrades by replacing their
// prior projection whenever Revision changes.
func (s *Service) DataPlaneIdentitySnapshot(ctx context.Context) (DataPlaneIdentitySnapshot, error) {
	var result DataPlaneIdentitySnapshot
	err := s.repository.WithTx(ctx, func(repository Repository) error {
		organization, err := repository.FindOrganization(ctx, DefaultOrganizationID)
		if err != nil {
			return err
		}
		workspaces, err := repository.ListWorkspaces(ctx, DefaultOrganizationID, false)
		if err != nil {
			return err
		}
		users, err := repository.ListUsers(ctx)
		if err != nil {
			return err
		}
		result.Organization = DataPlaneOrganization{ID: organization.ID, Name: organization.Name, Status: organization.Status, Revision: organization.Revision}
		result.Workspaces = make([]DataPlaneWorkspace, 0, len(workspaces))
		for _, workspace := range workspaces {
			result.Workspaces = append(result.Workspaces, DataPlaneWorkspace{ID: workspace.ID, TenantID: workspace.ID, Name: workspace.Name, Status: workspace.Status, Revision: workspace.Revision})
		}
		result.Users = make([]DataPlaneIdentity, 0, len(users))
		for _, user := range users {
			// Service users never authenticate to a data plane and own no data
			// plane resources yet, so they stay out of the identity projection.
			if user.IsService() || user.Status == UserDeleted {
				continue
			}
			projection, projectionErr := dataPlaneIdentity(ctx, repository, user)
			if projectionErr != nil {
				return projectionErr
			}
			result.Users = append(result.Users, projection)
		}
		return nil
	})
	if err != nil {
		return DataPlaneIdentitySnapshot{}, err
	}
	result.GeneratedAt = s.now().UTC()
	result.Revision = projectionDigest(struct {
		Organization DataPlaneOrganization `json:"organization"`
		Workspaces   []DataPlaneWorkspace  `json:"workspaces"`
		Users        []DataPlaneIdentity   `json:"users"`
	}{result.Organization, result.Workspaces, result.Users})
	return result, nil
}

func dataPlaneIdentity(ctx context.Context, repository Repository, user User) (DataPlaneIdentity, error) {
	organizationMemberships, err := repository.ListOrganizationMemberships(ctx, user.ID)
	if err != nil {
		return DataPlaneIdentity{}, err
	}
	platformRole := PlatformRoleMember
	for _, membership := range organizationMemberships {
		if membership.OrganizationID == DefaultOrganizationID {
			platformRole = membership.Role
			break
		}
	}
	memberships, err := repository.ListMemberships(ctx, user.ID)
	if err != nil {
		return DataPlaneIdentity{}, err
	}
	workspaceMemberships := make([]DataPlaneWorkspaceMembership, 0, len(memberships))
	for _, membership := range memberships {
		if membership.OrganizationID == "" || membership.OrganizationID == DefaultOrganizationID {
			workspaceMemberships = append(workspaceMemberships, DataPlaneWorkspaceMembership{WorkspaceID: membership.WorkspaceID, Role: membership.Role})
		}
	}
	sort.Slice(workspaceMemberships, func(i, j int) bool { return workspaceMemberships[i].WorkspaceID < workspaceMemberships[j].WorkspaceID })
	projection := DataPlaneIdentity{Subject: user.ID, Email: user.Email, DisplayName: user.DisplayName, Status: user.Status, PlatformRole: platformRole, WorkspaceMemberships: workspaceMemberships}
	projection.Revision = projectionDigest(struct {
		UserRevision         uint64                         `json:"userRevision"`
		Subject              string                         `json:"subject"`
		Email                string                         `json:"email"`
		DisplayName          string                         `json:"displayName"`
		Status               UserStatus                     `json:"status"`
		PlatformRole         PlatformRole                   `json:"platformRole"`
		WorkspaceMemberships []DataPlaneWorkspaceMembership `json:"workspaceMemberships"`
	}{user.Revision, projection.Subject, projection.Email, projection.DisplayName, projection.Status, projection.PlatformRole, projection.WorkspaceMemberships})
	return projection, nil
}

func projectionDigest(value any) string {
	raw, _ := json.Marshal(value)
	digest := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(digest[:])
}
