package planningstore

import (
	"context"
	"errors"
	"strings"
	"testing"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
)

func TestRegistryRejectsTamperedOrWrongScopeGeneratedSnapshot(t *testing.T) {
	registry := NewMemory()
	snapshot := generatedSnapshot(t, false)
	snapshot.WorkNodes[0].Title = "tampered"
	if _, err := registry.SaveGenerated(t.Context(), snapshot); !errors.Is(err, ErrInvalid) {
		t.Fatalf("SaveGenerated(tampered) error = %v", err)
	}
	snapshot = generatedSnapshot(t, false)
	if _, err := registry.SaveGenerated(t.Context(), snapshot); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.GetGenerated(t.Context(), "other", snapshot.TaskID, snapshot.Revision); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetGenerated(other workspace) error = %v", err)
	}
	if _, err := registry.ApproveGenerated(t.Context(), ApproveRequest{WorkspaceID: snapshot.WorkspaceID, TaskID: snapshot.TaskID, Revision: snapshot.Revision, ExpectedSHA256: strings.Repeat("0", 64), ApprovedBy: "reviewer"}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("ApproveGenerated(stale digest) error = %v", err)
	}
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
	service, err := flowplanner.New(flowplanner.Config{Agent: proposalAgent{proposal: flowplanner.Proposal{Source: flowplanner.Source{Kind: flowplanner.SourceGenerated}, Explanation: "generated for the task", Confidence: confidence, Risk: risk, WorkNodes: []flowspec.WorkNode{{ID: "implement", Title: "Implement", Kind: flowspec.WorkNodeGenerated, Prompt: "Implement retry", Model: "coding", Outputs: []string{"patch"}}}}}})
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
