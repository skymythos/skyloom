package identity_test

import (
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"testing"
)

func TestWorkspaceResourceWriteDoesNotGrantGovernance(t *testing.T) {
	for _, test := range []struct {
		name      string
		principal identity.Principal
		write     bool
		manage    bool
	}{
		{"member", identity.Principal{SubjectID: "member", Memberships: []identity.Membership{{WorkspaceID: "team", Role: identity.WorkspaceMember}}}, true, false},
		{"workspace admin", identity.Principal{SubjectID: "admin", Memberships: []identity.Membership{{WorkspaceID: "team", Role: identity.WorkspaceAdmin}}}, true, true},
		{"viewer", identity.Principal{SubjectID: "viewer", WorkspaceIDs: []string{"team"}, Memberships: []identity.Membership{{WorkspaceID: "team", Role: identity.WorkspaceViewer}}}, false, false},
		{"other workspace", identity.Principal{SubjectID: "member", Memberships: []identity.Membership{{WorkspaceID: "other", Role: identity.WorkspaceMember}}}, false, false},
		{"stale workspace IDs", identity.Principal{SubjectID: "member", WorkspaceIDs: []string{"team"}, Memberships: []identity.Membership{{WorkspaceID: "other", Role: identity.WorkspaceAdmin}}}, false, false},
		{"static member", identity.Principal{SubjectID: "member", WorkspaceIDs: []string{"team"}, Roles: []identity.Role{identity.RoleWorkspaceMember}}, true, false},
		{"no subject", identity.Principal{WorkspaceIDs: []string{"team"}}, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := test.principal.CanWriteWorkspace("team"); got != test.write {
				t.Fatalf("write = %v, want %v", got, test.write)
			}
			if got := test.principal.CanManageWorkspace("team"); got != test.manage {
				t.Fatalf("manage = %v, want %v", got, test.manage)
			}
			if test.principal.CanWriteWorkspace("") {
				t.Fatal("empty workspace granted writes")
			}
		})
	}
}
