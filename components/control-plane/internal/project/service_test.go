package project_test

import (
	"errors"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/project"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/projecttest"
)

func TestServiceOwnsMetadataWithoutKnowledgeContent(t *testing.T) {
	service, err := project.New(projecttest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{SubjectID: "admin", WorkspaceIDs: []string{"workspace-a"}, Roles: []identity.Role{identity.RoleWorkspaceAdmin}}
	value, err := service.Create(t.Context(), admin, project.CreateRequest{WorkspaceID: "workspace-a", Name: "Fusion"})
	if err != nil || value.ID == "" {
		t.Fatalf("create project = %#v, %v", value, err)
	}
	outsider := identity.Principal{SubjectID: "member", WorkspaceIDs: []string{"workspace-b"}}
	if _, err = service.Get(t.Context(), outsider, value.ID); !errors.Is(err, project.ErrForbidden) {
		t.Fatalf("cross-workspace read error = %v", err)
	}
}

func TestProjectCreationAllowsMemberAndRejectsReadOnlyOrForeignAccess(t *testing.T) {
	service, err := project.New(projecttest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name      string
		role      identity.WorkspaceRole
		workspace string
		want      error
	}{
		{"member", identity.WorkspaceMember, "workspace-a", nil},
		{"viewer", identity.WorkspaceViewer, "workspace-a", project.ErrForbidden},
		{"foreign admin", identity.WorkspaceAdmin, "workspace-b", project.ErrForbidden},
	} {
		t.Run(test.name, func(t *testing.T) {
			actor := identity.Principal{SubjectID: "member", Memberships: []identity.Membership{{WorkspaceID: test.workspace, Role: test.role}}}
			value, err := service.Create(t.Context(), actor, project.CreateRequest{WorkspaceID: "workspace-a", Name: "Shared project"})
			if !errors.Is(err, test.want) || test.want == nil && (value.ID == "" || value.CreatedBy != actor.SubjectID) {
				t.Fatalf("Create = %#v, %v; want %v", value, err, test.want)
			}
		})
	}
}
