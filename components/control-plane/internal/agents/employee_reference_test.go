package agentsservice

import (
	"errors"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"testing"
)

func TestEmployeeReferenceIsExclusiveAndVersionless(t *testing.T) {
	for _, scenario := range []struct {
		name  string
		ref   automation.AgentReference
		valid bool
	}{
		{"employee without revision", automation.AgentReference{EmployeeID: "employee"}, true},
		{"employee with legacy revision", automation.AgentReference{EmployeeID: "employee", EmployeeRevision: 3}, true},
		{"mixed", automation.AgentReference{EmployeeID: "employee", EmployeeRevision: 3, AssetID: "asset"}, false},
		{"orphan revision", automation.AgentReference{EmployeeRevision: 3, AssetID: "a", ReleaseID: "r", Version: "v", Digest: "d"}, false},
		{"legacy", automation.AgentReference{AssetID: "a", ReleaseID: "r", Version: "v", Digest: "d"}, true},
		{"whitespace", automation.AgentReference{EmployeeID: " employee ", EmployeeRevision: 3}, false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			if validAgentReference(&scenario.ref) != scenario.valid {
				t.Fatalf("%+v", scenario.ref)
			}
		})
	}
}

func TestNewAssignmentDoesNotAcceptLegacyHubReference(t *testing.T) {
	service, _, _, _ := credentialFixture(t)
	_, err := service.AssignHubAgent(t.Context(), principal(iam.WorkspaceMember), "new-assign", Assignment{WorkspaceID: "w", AgentRef: *fixtureLegacyDefinition().Graph.WorkNodes[0].AgentRef})
	if !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestSavePreservesExistingLegacyButRejectsNewHubAssignments(t *testing.T) {
	legacy := fixtureLegacyDefinition()
	store := &memoryStore{definition: legacy}
	service := &Service{Store: store}
	actor := principal(iam.WorkspaceMember)
	if _, err := service.Save(t.Context(), actor, legacy, 0); err != nil {
		t.Fatalf("existing legacy lost: %v", err)
	}
	for _, change := range []func(*automation.Definition){
		func(def *automation.Definition) { def.ID = "new-flow"; store.definition = automation.Definition{} },
		func(def *automation.Definition) { def.Graph.WorkNodes[0].ID = "new-node" },
		func(def *automation.Definition) {
			ref := *def.Graph.WorkNodes[0].AgentRef
			ref.Version = "2.0.0"
			def.Graph.WorkNodes[0].AgentRef = &ref
		},
	} {
		def := fixtureLegacyDefinition()
		store.definition = fixtureLegacyDefinition()
		change(&def)
		if _, err := service.Save(t.Context(), actor, def, 0); !errors.Is(err, ErrInvalid) {
			t.Fatalf("new Hub assignment accepted: %v", err)
		}
	}
}

func TestLegacyHubPlanRemainsExecutable(t *testing.T) {
	def := fixtureLegacyDefinition()
	service, store, _, _ := credentialFixture(t)
	store.definition = def
	revision, err := service.Check(t.Context(), principal(iam.WorkspaceMember), def)
	if err != nil {
		t.Fatal(err)
	}
	if err = service.verifyHubPlan(t.Context(), principal(iam.WorkspaceMember), revision); err != nil {
		t.Fatal(err)
	}
}

func TestAutomationDraftCannotPersistUnauthorizedEmployeeBinding(t *testing.T) {
	service, store, _, _ := credentialFixture(t)
	def := definition()
	def.Graph.WorkNodes[0].AgentRef = &automation.AgentReference{EmployeeID: "foreign", EmployeeRevision: 1}
	for _, save := range []func() error{
		func() error { _, err := service.Save(t.Context(), principal(iam.WorkspaceMember), def, 1); return err },
		func() error {
			_, err := service.SaveFlow(t.Context(), principal(iam.WorkspaceMember), def, 1)
			return err
		},
		func() error {
			_, err := service.SaveCurrentFlow(t.Context(), principal(iam.WorkspaceMember), def, 1)
			return err
		},
	} {
		if err := save(); !errors.Is(err, ErrForbidden) {
			t.Fatal(err)
		}
		if store.definition.Graph.WorkNodes[0].AgentRef.EmployeeID == "foreign" {
			t.Fatal("unauthorized draft was persisted")
		}
	}
}

func TestEmployeeMCPToolPoliciesCannotBeAuthoredInAutomationNode(t *testing.T) {
	service, _, _, _ := credentialFixture(t)
	for _, employeeID := range []string{"", "employee"} {
		def := definition()
		node := &def.Graph.WorkNodes[0]
		node.AgentRef = nil
		if employeeID != "" {
			node.AgentRef = &automation.AgentReference{EmployeeID: employeeID, EmployeeRevision: 1}
		}
		node.MCPToolPolicies = map[string]map[string]string{testMCP: {"write": "allow"}}
		if _, err := service.Save(t.Context(), principal(iam.WorkspaceMember), def, 1); !errors.Is(err, ErrInvalid) {
			t.Fatalf("draft accepted server-resolved MCP policies: %v", err)
		}
	}
}
