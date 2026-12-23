package identity

import (
	"context"
	"strings"
	"time"
)

type CreateWorkspaceInput struct {
	OrganizationID string `json:"organizationId"`
	Name           string `json:"name"`
	Region         string `json:"region"`
}

func (s *Service) ListWorkspaces(ctx context.Context, principal Principal) ([]Workspace, error) {
	if principal.SubjectID == "" {
		return nil, ErrForbidden
	}
	if principal.CanOperatePlatform() || HasAuthorizerGrant(ctx, GrantPlatformWorkspacesRead, "") || HasAuthorizerGrant(ctx, GrantPlatformWorkspacesManage, "") {
		return s.repository.ListWorkspaces(ctx, "", true)
	}
	allowed := map[string]bool{}
	for _, membership := range principal.OrganizationMemberships {
		if membership.Role == OrganizationAdmin {
			allowed[membership.OrganizationID] = true
		}
	}
	values := []Workspace{}
	for organizationID := range allowed {
		rows, err := s.repository.ListWorkspaces(ctx, organizationID, false)
		if err != nil {
			return nil, err
		}
		values = append(values, rows...)
	}
	return values, nil
}

func (s *Service) CreateWorkspace(ctx context.Context, principal Principal, input CreateWorkspaceInput) (Workspace, error) {
	if !principal.CanOperatePlatform() && !HasAuthorizerGrant(ctx, GrantPlatformWorkspacesManage, "") {
		return Workspace{}, ErrForbidden
	}
	input.OrganizationID, input.Name, input.Region = strings.TrimSpace(input.OrganizationID), strings.TrimSpace(input.Name), strings.TrimSpace(input.Region)
	if input.OrganizationID == "" || input.Name == "" || len(input.Name) > 120 || input.Region == "" || len(input.Region) > 80 {
		return Workspace{}, ErrInvalid
	}
	id, err := newUUID()
	if err != nil {
		return Workspace{}, err
	}
	now := s.now().UTC()
	value := Workspace{ID: id, OrganizationID: input.OrganizationID, Name: input.Name, Region: input.Region, Status: "active", Revision: 1, CreatedAt: now, UpdatedAt: now}
	err = s.repository.WithTx(ctx, func(repo Repository) error {
		organization, err := repo.FindOrganization(ctx, input.OrganizationID)
		if err != nil || organization.Status != OrganizationActive {
			return ErrInvalid
		}
		if err = repo.CreateWorkspace(ctx, value); err != nil {
			return err
		}
		return repo.UpsertMembership(ctx, Membership{UserID: principal.SubjectID, WorkspaceID: value.ID, OrganizationID: value.OrganizationID, Role: WorkspaceAdmin, CreatedAt: now})
	})
	if err != nil {
		return Workspace{}, err
	}
	return value, nil
}

func (s *Service) ArchiveWorkspace(ctx context.Context, principal Principal, workspaceID string, expectedRevision uint64) (Workspace, error) {
	if !principal.CanOperatePlatform() && !HasAuthorizerGrant(ctx, GrantPlatformWorkspacesManage, "") {
		return Workspace{}, ErrForbidden
	}
	value, err := s.repository.FindWorkspace(ctx, strings.TrimSpace(workspaceID))
	if err != nil {
		return Workspace{}, err
	}
	if value.Public || value.Status != "active" || expectedRevision == 0 {
		return Workspace{}, ErrInvalid
	}
	now := s.now().UTC()
	value.Status, value.UpdatedAt, value.ArchivedAt = "archived", now, &now
	return s.repository.SaveWorkspace(ctx, value, expectedRevision)
}

func (s *Service) RestoreWorkspace(ctx context.Context, principal Principal, workspaceID string, expectedRevision uint64) (Workspace, error) {
	if !principal.CanOperatePlatform() && !HasAuthorizerGrant(ctx, GrantPlatformWorkspacesManage, "") {
		return Workspace{}, ErrForbidden
	}
	value, err := s.repository.FindWorkspace(ctx, strings.TrimSpace(workspaceID))
	if err != nil {
		return Workspace{}, err
	}
	now := s.now().UTC()
	if value.Public || value.Status != "archived" || value.ArchivedAt == nil || expectedRevision == 0 || now.After(value.ArchivedAt.Add(7*24*time.Hour)) {
		return Workspace{}, ErrInvalid
	}
	value.Status, value.UpdatedAt, value.ArchivedAt = "active", now, nil
	return s.repository.SaveWorkspace(ctx, value, expectedRevision)
}
