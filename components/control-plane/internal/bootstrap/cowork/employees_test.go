package cowork

import (
	"context"
	"errors"
	"strings"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type coworkEmployeeFixture struct {
	value            employee.View
	err              error
	owner, workspace string
}

func (f *coworkEmployeeFixture) Get(_ context.Context, p iam.Principal, _ string, scope employee.ExecutionScope) (employee.View, error) {
	f.owner, f.workspace = p.SubjectID, scope.WorkspaceID
	return f.value, f.err
}
func coworkEmployeeValue() employee.View {
	return employee.View{Instance: employee.Instance{EmployeeID: "employee", OwnerUserID: "member", Kind: employee.Professional, Lifecycle: employee.Active, Revision: 3, Configuration: &employee.Configuration{Instructions: "Employee instructions", DefaultModel: &employee.ModelRef{GatewayID: "gateway", Model: "model"}, Capabilities: []employee.CapabilityRef{{Kind: "skill", Name: "notes", AssetID: "skill", Version: "1.0.0", Digest: "sha256:" + strings.Repeat("a", 64)}}}}}
}
func testEmployeeManagedRole(value employee.Instance) *assetlibrary.ManagedRoleSpec {
	if value.Configuration == nil {
		return nil
	}
	config := value.Configuration
	role := &assetlibrary.ManagedRoleSpec{AgentKind: assetlibrary.AgentExecutionManagedRole, SchemaVersion: "v1", Name: "employee-" + value.EmployeeID, DisplayName: value.DisplayName, Description: config.Responsibility, Instructions: config.Instructions, Roles: config.Roles, CapabilityRefs: []assetlibrary.ManagedCapabilityReference{}}
	if config.DefaultModel != nil {
		role.DefaultModel = &assetlibrary.ManagedModelRecommendation{GatewayID: config.DefaultModel.GatewayID, Model: config.DefaultModel.Model}
	}
	for _, ref := range config.Capabilities {
		role.CapabilityRefs = append(role.CapabilityRefs, assetlibrary.ManagedCapabilityReference{Kind: ref.Kind, Name: ref.Name, Version: ref.Version, Digest: ref.Digest, AssetID: ref.AssetID})
	}
	return role
}

func TestCoworkEmployeeResolvesLatestConfigurationImmediatelyAfterSave(t *testing.T) {
	t.Parallel()
	registry := hubRegistry(t)
	principal := credentialMemberPrincipal()
	principal.SubjectID = "member"
	directory := &coworkEmployeeFixture{value: coworkEmployeeValue()}
	resolver := HubAgents{Models: registry, Employees: directory, RoleFromEmployee: testEmployeeManagedRole}
	ref := automation.AgentReference{EmployeeID: "employee"}
	agent, err := resolver.Resolve(t.Context(), principal, credentialWorkspace, ref, "")
	if err != nil || agent.Instructions != "Employee instructions" || agent.Model != "gateway::model" || agent.RuntimeID != "codex" || len(agent.Capabilities) != 1 || directory.owner != "member" || directory.workspace != credentialWorkspace {
		t.Fatalf("agent=%+v err=%v", agent, err)
	}
	directory.value.Revision++
	directory.value.Configuration.Instructions = "Updated employee instructions"
	updated, err := resolver.Resolve(t.Context(), principal, credentialWorkspace, automation.AgentReference{EmployeeID: "employee", EmployeeRevision: 1}, "")
	if err != nil || updated.Instructions != "Updated employee instructions" {
		t.Fatalf("expected saved employee changes to take effect immediately without revision mismatch, got %+v err=%v", updated, err)
	}
}
func TestCoworkEmployeeRejectsOtherOwnersRetirementAndMissingConfiguration(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"owner", "retired", "root", "configuration"} {
		t.Run(scenario, func(t *testing.T) {
			value := coworkEmployeeValue()
			switch scenario {
			case "owner":
				value.OwnerUserID = "another"
			case "retired":
				value.Lifecycle = employee.Retired
			case "root":
				value.Kind = employee.Root
			case "configuration":
				value.Configuration = nil
			}
			resolver := HubAgents{Employees: &coworkEmployeeFixture{value: value}}
			if _, err := resolver.selectedRole(t.Context(), iam.Principal{SubjectID: "member"}, "workspace", automation.AgentReference{EmployeeID: "employee", EmployeeRevision: 3}); !errors.Is(err, agentsservice.ErrForbidden) {
				t.Fatal(err)
			}
		})
	}
}
func TestCoworkEmployeeErrorsPreserveAuthorizationAndRevision(t *testing.T) {
	t.Parallel()
	for _, scenario := range []struct{ in, want error }{{employee.ErrNotFound, agentsservice.ErrForbidden}, {employee.ErrForbidden, agentsservice.ErrForbidden}, {employee.ErrRevisionConflict, agentsservice.ErrConflict}, {employee.ErrUnavailable, agentsservice.ErrUnavailable}} {
		if got := employeeError(scenario.in); !errors.Is(got, scenario.want) {
			t.Fatal(got)
		}
	}
}
