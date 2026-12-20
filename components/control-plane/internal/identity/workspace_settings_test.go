package identity_test

import (
	"errors"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	"strings"
	"testing"
)

func workspaceSettingsFixture(t *testing.T) (*identity.Service, identity.Workspace, identity.Principal) {
	t.Helper()
	repo := identitytest.NewMemoryRepository()
	value := identity.Workspace{ID: "workspace-a", OrganizationID: "organization-a", Name: "Original", Region: "local", Status: "active", Revision: 1}
	if err := repo.CreateWorkspace(t.Context(), value); err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-a", Memberships: []identity.Membership{{WorkspaceID: value.ID, Role: identity.WorkspaceAdmin}, {WorkspaceID: "workspace-b", Role: identity.WorkspaceMember}}, Roles: []identity.Role{identity.RoleWorkspaceAdmin}}
	return identity.NewService(repo), value, principal
}

func TestWorkspaceSettingsAdminChangesOnlyBusinessMetadata(t *testing.T) {
	service, original, principal := workspaceSettingsFixture(t)
	updated, err := service.UpdateWorkspaceSettings(t.Context(), principal, identity.UpdateWorkspaceInput{WorkspaceID: original.ID, Name: " Team ", Description: " Shared work ", ExpectedRevision: 1})
	if err != nil || updated.Name != "Team" || updated.Description != "Shared work" || updated.Revision != 2 {
		t.Fatalf("metadata update = %#v, %v", updated, err)
	}
	if updated.Region != original.Region || updated.OrganizationID != original.OrganizationID || updated.Public != original.Public || updated.Status != original.Status {
		t.Fatal("metadata command altered infrastructure or ownership")
	}
	loaded, err := service.GetWorkspaceSettings(t.Context(), principal, original.ID)
	if err != nil || loaded.Description != updated.Description {
		t.Fatalf("metadata read = %#v, %v", loaded, err)
	}
	if _, err := service.UpdateWorkspaceSettings(t.Context(), principal, identity.UpdateWorkspaceInput{WorkspaceID: original.ID, Name: "Stale", ExpectedRevision: 1}); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("stale version error = %v", err)
	}
}

func TestWorkspaceSettingsRejectsOtherWorkspaceAndInvalidInput(t *testing.T) {
	service, original, principal := workspaceSettingsFixture(t)
	for _, target := range []string{"workspace-b", "workspace-c", ""} {
		if _, err := service.GetWorkspaceSettings(t.Context(), principal, target); !errors.Is(err, identity.ErrForbidden) {
			t.Fatalf("read %q = %v", target, err)
		}
		if _, err := service.UpdateWorkspaceSettings(t.Context(), principal, identity.UpdateWorkspaceInput{WorkspaceID: target, Name: "Foreign", ExpectedRevision: 1}); !errors.Is(err, identity.ErrForbidden) {
			t.Fatalf("update %q = %v", target, err)
		}
	}
	for _, input := range []identity.UpdateWorkspaceInput{{Name: ""}, {Name: strings.Repeat("n", 121)}, {Name: "Team", Description: strings.Repeat("d", 4001)}, {Name: "Team", Description: "bad\x00value"}} {
		input.WorkspaceID, input.ExpectedRevision = original.ID, 1
		if _, err := service.UpdateWorkspaceSettings(t.Context(), principal, input); !errors.Is(err, identity.ErrInvalid) {
			t.Fatalf("invalid metadata error = %v", err)
		}
	}
}

func TestWorkspaceSettingsArchivedWorkspaceIsReadOnly(t *testing.T) {
	service, original, principal := workspaceSettingsFixture(t)
	archived, err := service.ArchiveWorkspace(t.Context(), identity.Principal{SubjectID: "platform", Roles: []identity.Role{identity.RoleSystemAdmin}}, original.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.UpdateWorkspaceSettings(t.Context(), principal, identity.UpdateWorkspaceInput{WorkspaceID: original.ID, Name: "Changed", ExpectedRevision: archived.Revision}); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("archived update = %v", err)
	}
}
