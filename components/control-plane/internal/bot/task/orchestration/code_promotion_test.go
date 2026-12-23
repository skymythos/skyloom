package remotetask

import (
	"context"
	"encoding/json"
	"testing"

	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
)

func TestFrozenExecutableFlowPreservesExplicitCodePromotion(t *testing.T) {
	const proposalJSON = `{
		"source":{"kind":"generated"},
		"explanation":"Implement, verify, then repair the requested change.",
		"confidence":0.95,
		"risk":"low",
		"worknodes":[
			{"id":"implement","title":"Implement","kind":"generated","prompt":"Implement the change.","model":"coding","outputs":["patch"],"promoteChanges":true},
			{"id":"verify","title":"Verify","kind":"generated","prompt":"Verify the change.","model":"coding","dependsOn":["implement"],"inputs":["implement.patch"],"outputs":["verification"],"promoteChanges":false},
			{"id":"repair","title":"Repair","kind":"generated","prompt":"Repair any failed verification.","model":"coding","dependsOn":["implement","verify"],"inputs":["implement.patch","verify.verification"],"outputs":["repair"],"promoteChanges":true}
		]
	}`

	service, err := flowplanner.New(flowplanner.Config{Agent: flowplanner.AgentFunc(func(context.Context, flowplanner.AgentRequest) (flowplanner.Proposal, error) {
		var proposal flowplanner.Proposal
		err := json.Unmarshal([]byte(proposalJSON), &proposal)
		return proposal, err
	})})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := service.Plan(t.Context(), flowplanner.Request{
		TaskID: "task-code-promotion", WorkspaceID: "workspace-a", Intent: "Fix the implementation.", Revision: 1,
		Policy: flowplanner.CapabilityPolicy{Models: []string{"coding"}},
	})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	flow, err := frozenExecutableFlow(CreateRequest{FrozenFlow: &snapshot})
	if err != nil {
		t.Fatalf("compile frozen flow: %v", err)
	}
	if len(flow.WorkNodes) != 3 {
		t.Fatalf("worknodes = %d, want 3", len(flow.WorkNodes))
	}
	stages := make(map[string]ExecutableStage, len(flow.WorkNodes))
	for _, stage := range flow.WorkNodes {
		stages[stage.ID] = stage
	}
	if !stages["implement"].PromoteChanges || stages["verify"].PromoteChanges || !stages["repair"].PromoteChanges {
		t.Fatalf("promote semantics = %#v", flow.WorkNodes)
	}
	if got := stages["verify"].Inputs; len(got) != 1 || got[0] != "implement.patch" {
		t.Fatalf("verification inputs = %#v", got)
	}
	if got := stages["repair"].Inputs; len(got) != 2 || got[0] != "implement.patch" || got[1] != "verify.verification" {
		t.Fatalf("repair inputs = %#v", got)
	}
	if got := stages["implement"].Outputs; len(got) != 1 || got[0] != "implement.patch" {
		t.Fatalf("compiled outputs = %#v", got)
	}
}

func TestNewCodePromotionValidationPreservesHistoricalFlowRead(t *testing.T) {
	legacy := ExecutableFlow{WorkNodes: []ExecutableStage{
		{ID: "backend", PromoteChanges: true},
		{ID: "frontend", PromoteChanges: true},
	}}
	flow, err := frozenExecutableFlow(CreateRequest{ExecutableFlow: &legacy})
	if err != nil {
		t.Fatalf("historical frozen flow must remain readable: %v", err)
	}
	if err := validateNewCodePromotion(flow); err == nil {
		t.Fatal("new plan must reject unordered code writers")
	}
	flow.WorkNodes[1].DependsOn = []string{"backend"}
	if err := validateNewCodePromotion(flow); err != nil {
		t.Fatalf("new ordered code plan: %v", err)
	}
}
