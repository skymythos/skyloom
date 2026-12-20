package identity_test

import (
	"errors"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	"github.com/google/uuid"
)

func TestSystemAdminCreatesAndArchivesWorkspace(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	now := time.Date(2026, 8, 22, 10, 0, 0, 0, time.UTC)
	admin := identity.User{ID: "00000000-0000-4000-8000-000000000010", Email: "admin@example.com", DisplayName: "Admin", Status: identity.UserActive, CreatedAt: now, UpdatedAt: now}
	if err := repository.CreateUser(t.Context(), admin); err != nil {
		t.Fatal(err)
	}
	organization := identity.Organization{ID: "00000000-0000-4000-8000-000000000020", Slug: "acme", Name: "Acme", Status: identity.OrganizationActive, Revision: 1, CreatedAt: now, UpdatedAt: now}
	if err := repository.CreateOrganization(t.Context(), organization); err != nil {
		t.Fatal(err)
	}
	service := identity.NewService(repository)
	identity.SetNow(service, func() time.Time { return now })
	principal := identity.Principal{SubjectID: admin.ID, Roles: []identity.Role{identity.RoleSystemAdmin}}
	workspace, err := service.CreateWorkspace(t.Context(), principal, identity.CreateWorkspaceInput{OrganizationID: organization.ID, Name: "Acme Dev", Region: "ap-southeast-1"})
	if err != nil {
		t.Fatal(err)
	}
	if workspace.Status != "active" || workspace.Revision != 1 || workspace.Region != "ap-southeast-1" {
		t.Fatalf("workspace = %#v", workspace)
	}
	if _, err := uuid.Parse(workspace.ID); err != nil {
		t.Fatalf("workspace ID = %q, want UUID: %v", workspace.ID, err)
	}
	rows, err := service.ListWorkspaces(t.Context(), principal)
	if err != nil || len(rows) != 1 {
		t.Fatalf("ListWorkspaces() = %#v, %v", rows, err)
	}
	archived, err := service.ArchiveWorkspace(t.Context(), principal, workspace.ID, workspace.Revision)
	if err != nil || archived.Status != "archived" || archived.Revision != 2 || archived.ArchivedAt == nil {
		t.Fatalf("ArchiveWorkspace() = %#v, %v", archived, err)
	}
	if _, err = service.ArchiveWorkspace(t.Context(), principal, workspace.ID, workspace.Revision); !errors.Is(err, identity.ErrInvalid) {
		t.Fatalf("second archive error = %v", err)
	}
	restored, err := service.RestoreWorkspace(t.Context(), principal, archived.ID, archived.Revision)
	if err != nil || restored.Status != "active" || restored.Revision != 3 || restored.ArchivedAt != nil {
		t.Fatalf("RestoreWorkspace() = %#v, %v", restored, err)
	}
}

func TestWorkspaceLifecycleRejectsMember(t *testing.T) {
	service := identity.NewService(identitytest.NewMemoryRepository())
	member := identity.Principal{SubjectID: "member", Roles: []identity.Role{identity.RoleWorkspaceMember}}
	if _, err := service.CreateWorkspace(t.Context(), member, identity.CreateWorkspaceInput{OrganizationID: identity.DefaultOrganizationID, Name: "Acme", Region: "local"}); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("CreateWorkspace() error = %v", err)
	}
	if _, err := service.RestoreWorkspace(t.Context(), member, "acme-dev", 1); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("RestoreWorkspace() error = %v", err)
	}
}

func TestWorkspaceRestoreExpiresAfterSevenDays(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	now := time.Date(2026, 8, 22, 10, 0, 0, 0, time.UTC)
	archivedAt := now.Add(-7*24*time.Hour - time.Second)
	workspace := identity.Workspace{ID: "expired-restore", OrganizationID: identity.DefaultOrganizationID, Name: "Expired", Region: "local", Status: "archived", Revision: 2, CreatedAt: now.Add(-30 * 24 * time.Hour), UpdatedAt: archivedAt, ArchivedAt: &archivedAt}
	if err := repository.CreateWorkspace(t.Context(), workspace); err != nil {
		t.Fatal(err)
	}
	service := identity.NewService(repository)
	identity.SetNow(service, func() time.Time { return now })
	principal := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	if _, err := service.RestoreWorkspace(t.Context(), principal, workspace.ID, workspace.Revision); !errors.Is(err, identity.ErrInvalid) {
		t.Fatalf("expired RestoreWorkspace() error = %v", err)
	}
}
