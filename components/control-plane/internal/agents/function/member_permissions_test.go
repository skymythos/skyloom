package serverless

import (
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestMembersManageSharedFunctionsAndTriggers(t *testing.T) {
	service, _ := New(newMemoryRepository(), &recordingTasks{}, staticFlows{})
	owner := functionMember("owner", "workspace-a", iam.WorkspaceMember)
	member := functionMember("member", "workspace-a", iam.WorkspaceMember)
	function, err := service.SaveFunction(t.Context(), owner, SaveFunctionRequest{Function: sharedFunction()})
	if err != nil {
		t.Fatal(err)
	}
	function.Name = "Edited by member"
	function, err = service.SaveFunction(t.Context(), member, SaveFunctionRequest{Function: function, ExpectedRevision: function.Revision})
	if err != nil || function.CreatedBy != owner.SubjectID || function.Revision != 2 {
		t.Fatalf("edit shared function = %#v, %v", function, err)
	}
	trigger, err := service.SaveTrigger(t.Context(), member, SaveTriggerRequest{Trigger: Trigger{ID: "manual", WorkspaceID: "workspace-a", FunctionID: function.ID, Name: "Manual", Type: "manual"}})
	if err != nil {
		t.Fatal(err)
	}
	trigger.Name = "Edited trigger"
	trigger, err = service.SaveTrigger(t.Context(), owner, SaveTriggerRequest{Trigger: trigger, ExpectedRevision: trigger.Revision})
	if err != nil || trigger.CreatedBy != member.SubjectID || trigger.Revision != 2 {
		t.Fatalf("edit shared trigger = %#v, %v", trigger, err)
	}
	if err := service.DeleteTrigger(t.Context(), owner, "workspace-a", trigger.ID, trigger.Revision); err != nil {
		t.Fatal(err)
	}
	if err := service.DeleteFunction(t.Context(), member, "workspace-a", function.ID, function.Revision); err != nil {
		t.Fatal(err)
	}
}

func TestFunctionWritesRejectViewerAndFormerOwner(t *testing.T) {
	service, _ := New(newMemoryRepository(), &recordingTasks{}, staticFlows{})
	owner := functionMember("owner", "workspace-a", iam.WorkspaceMember)
	function, err := service.SaveFunction(t.Context(), owner, SaveFunctionRequest{Function: sharedFunction()})
	if err != nil {
		t.Fatal(err)
	}
	trigger, err := service.SaveTrigger(t.Context(), owner, SaveTriggerRequest{Trigger: Trigger{ID: "manual", WorkspaceID: "workspace-a", FunctionID: function.ID, Name: "Manual", Type: "manual"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, actor := range []iam.Principal{
		functionMember("owner", "workspace-a", iam.WorkspaceViewer),
		functionMember("owner", "workspace-b", iam.WorkspaceAdmin),
		{SubjectID: "platform", Roles: []iam.Role{iam.RoleSystemAdmin}},
	} {
		if _, err := service.SaveFunction(t.Context(), actor, SaveFunctionRequest{Function: function, ExpectedRevision: function.Revision}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("unauthorized function save = %v", err)
		}
		if _, err := service.SaveTrigger(t.Context(), actor, SaveTriggerRequest{Trigger: trigger, ExpectedRevision: trigger.Revision}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("unauthorized trigger save = %v", err)
		}
		if err := service.DeleteTrigger(t.Context(), actor, "workspace-a", trigger.ID, trigger.Revision); !errors.Is(err, ErrForbidden) {
			t.Fatalf("unauthorized trigger delete = %v", err)
		}
		if err := service.DeleteFunction(t.Context(), actor, "workspace-a", function.ID, function.Revision); !errors.Is(err, ErrForbidden) {
			t.Fatalf("unauthorized function delete = %v", err)
		}
	}
}

func functionMember(subject, workspace string, role iam.WorkspaceRole) iam.Principal {
	return iam.Principal{SubjectID: subject, Memberships: []iam.Membership{{WorkspaceID: workspace, Role: role}}}
}

func sharedFunction() Function {
	return Function{ID: "shared", WorkspaceID: "workspace-a", Name: "Shared", FlowID: "feature-delivery", FlowVersion: "1.4.2", Repository: "repo", BaseBranch: "main", GatewayID: "gateway", Model: "model"}
}
