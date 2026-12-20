package agentsservice

import (
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestAuthorizeDiagnosticRunRequiresContentPermission(t *testing.T) {
	store := &memoryStore{run: automation.Run{ID: "run-a", WorkspaceID: "w", CreatedBy: "owner"}}
	service := &Service{Store: store}
	for _, test := range []struct {
		name      string
		principal iam.Principal
		allowed   bool
	}{
		{name: "owner", principal: iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"w"}}, allowed: true},
		{name: "metadata member", principal: principal(iam.WorkspaceMember)},
		{name: "workspace admin", principal: principal(iam.WorkspaceAdmin), allowed: true},
		{name: "foreign workspace admin", principal: iam.Principal{SubjectID: "other", WorkspaceIDs: []string{"w"}, Memberships: []iam.Membership{{WorkspaceID: "other", Role: iam.WorkspaceAdmin}}}},
		{name: "missing workspace", principal: iam.Principal{SubjectID: "owner"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			run, err := service.AuthorizeDiagnosticRun(t.Context(), test.principal, "w", "run-a")
			if test.allowed {
				if err != nil || run.ID != "run-a" {
					t.Fatalf("run=%+v err=%v", run, err)
				}
			} else if !errors.Is(err, ErrForbidden) {
				t.Fatalf("error=%v", err)
			}
		})
	}
}
