package flowdesign

import (
	"context"
	"errors"
	"testing"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	planningstore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/store"
)

func TestRegistryGeneratedSnapshotApprovalAndPromotion(t *testing.T) {
	registry := planningstore.NewMemory()
	promoter := NewPromotion(flowregistry.NewMemory(), registry)
	snapshot := generatedSnapshot(t, true)
	saved, err := registry.SaveGenerated(t.Context(), snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Approved || saved.Scope != planningstore.ScopeWorkspace {
		t.Fatalf("saved = %#v", saved)
	}
	if _, err := promoter.PromoteGenerated(t.Context(), PromoteRequest{WorkspaceID: snapshot.WorkspaceID, TaskID: snapshot.TaskID, Revision: snapshot.Revision, ExpectedSHA256: snapshot.SHA256, Name: "payment-remediation", Title: "Payment remediation"}); !errors.Is(err, planningstore.ErrApprovalRequired) {
		t.Fatalf("promote pending generated flow error = %v", err)
	}
	approved, err := registry.ApproveGenerated(t.Context(), planningstore.ApproveRequest{WorkspaceID: snapshot.WorkspaceID, TaskID: snapshot.TaskID, Revision: snapshot.Revision, ExpectedSHA256: snapshot.SHA256, ApprovedBy: "reviewer-a"})
	if err != nil || !approved.Approved || approved.ApprovedBy != "reviewer-a" {
		t.Fatalf("ApproveGenerated() = %#v, %v", approved, err)
	}
	promoted, err := promoter.PromoteGenerated(t.Context(), PromoteRequest{WorkspaceID: snapshot.WorkspaceID, TaskID: snapshot.TaskID, Revision: snapshot.Revision, ExpectedSHA256: snapshot.SHA256, Name: "payment-remediation", Title: "Payment remediation", ExpectedRevision: 0})
	if err != nil {
		t.Fatal(err)
	}
	if promoted.Scope != flowregistry.ScopeWorkspace || promoted.Draft == nil || promoted.Draft.Revision != 1 || len(promoted.Draft.Spec.WorkNodes) != len(snapshot.WorkNodes) {
		t.Fatalf("promoted = %#v", promoted)
	}
}

func validSpec() flowregistry.Spec {
	return flowregistry.Spec{Title: "Payment retry", WorkNodes: []flowspec.WorkNode{{ID: "implement", Title: "Implement", Kind: flowspec.WorkNodeGenerated, Prompt: "Implement retry", Model: "coding", Outputs: []string{"patch"}}}}
}

func generatedSnapshot(t *testing.T, approvalRequired bool) flowplanner.Snapshot {
	return generatedSnapshotForWorkspace(t, "payments", approvalRequired)
}

func generatedSnapshotForWorkspace(t *testing.T, workspaceID string, approvalRequired bool) flowplanner.Snapshot {
	t.Helper()
	risk := flowplanner.RiskLow
	confidence := 0.9
	if approvalRequired {
		risk, confidence = flowplanner.RiskHigh, 0.5
	}
	service, err := flowplanner.New(flowplanner.Config{Agent: proposalAgent{proposal: flowplanner.Proposal{Source: flowplanner.Source{Kind: flowplanner.SourceGenerated}, Explanation: "generated for the task", Confidence: confidence, Risk: risk, WorkNodes: validSpec().WorkNodes}}})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := service.Plan(t.Context(), flowplanner.Request{TaskID: "task-123", WorkspaceID: workspaceID, Intent: "repair retries", Revision: 1, Policy: flowplanner.CapabilityPolicy{Models: []string{"coding"}}})
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func (agent proposalAgent) Propose(context.Context, flowplanner.AgentRequest) (flowplanner.Proposal, error) {
	return agent.proposal, nil
}

type proposalAgent struct{ proposal flowplanner.Proposal }
