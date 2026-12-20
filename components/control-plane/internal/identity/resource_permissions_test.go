package identity_test

import (
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"testing"
)

func TestResourceEditingAndDeletionPermissions(t *testing.T) {
	member := func(subject, workspace string, role identity.WorkspaceRole) identity.Principal {
		return identity.Principal{SubjectID: subject, Memberships: []identity.Membership{{WorkspaceID: workspace, Role: role}}}
	}
	for _, test := range []struct {
		name              string
		actor             identity.Principal
		workspace, author string
		edit, delete      bool
	}{
		{"author", member("author", "team", identity.WorkspaceMember), "team", "author", true, true},
		{"shared editor", member("editor", "team", identity.WorkspaceMember), "team", "author", true, false},
		{"unknown creator", member("editor", "team", identity.WorkspaceMember), "team", "", true, false},
		{"workspace admin", member("admin", "team", identity.WorkspaceAdmin), "team", "", true, true},
		{"viewer author", member("author", "team", identity.WorkspaceViewer), "team", "author", false, false},
		{"foreign author", member("author", "other", identity.WorkspaceAdmin), "team", "author", false, false},
		{"platform admin", identity.Principal{SubjectID: "admin", PlatformRole: identity.PlatformRoleAdmin}, "team", "", true, true},
		{"operations", identity.Principal{SubjectID: "operator", PlatformRole: identity.PlatformRoleOperations, Roles: []identity.Role{identity.RoleSystemAdmin}}, "team", "operator", false, false},
		{"legacy system marker", identity.Principal{SubjectID: "operator", Roles: []identity.Role{identity.RoleSystemAdmin}}, "team", "operator", false, false},
		{"static platform admin", identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RolePlatformAdmin}}, "team", "", true, true},
		{"static author", identity.Principal{SubjectID: "author", WorkspaceIDs: []string{"team"}}, "team", "author", true, true},
		{"static editor", identity.Principal{SubjectID: "editor", WorkspaceIDs: []string{"team"}}, "team", "author", true, false},
		{"static workspace admin", identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleWorkspaceAdmin}, WorkspaceIDs: []string{"team"}}, "team", "", true, true},
		{"membership overrides static", identity.Principal{SubjectID: "author", WorkspaceIDs: []string{"team"}, Memberships: []identity.Membership{{WorkspaceID: "other", Role: identity.WorkspaceAdmin}}}, "team", "author", false, false},
		{"anonymous", identity.Principal{}, "team", "", false, false},
		{"missing workspace", member("author", "team", identity.WorkspaceMember), "", "author", false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := test.actor.CanWriteWorkspace(test.workspace); got != test.edit {
				t.Fatalf("edit=%v, want %v", got, test.edit)
			}
			if got := test.actor.CanMaintainResource(test.workspace, test.author); got != test.delete {
				t.Fatalf("delete=%v, want %v", got, test.delete)
			}
		})
	}
	if (identity.Principal{SubjectID: "admin", PlatformRole: identity.PlatformRoleAdmin}).CanAccessWorkspace("team") {
		t.Fatal("resource admin authority expanded workspace conversation access")
	}
	if (identity.Principal{SubjectID: "author", WorkspaceIDs: []string{""}}).CanAccessWorkspace("") {
		t.Fatal("empty workspace authorized")
	}
}
