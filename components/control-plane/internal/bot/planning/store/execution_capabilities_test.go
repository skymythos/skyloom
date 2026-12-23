package planningstore

import (
	"testing"
	"time"

	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

func TestGeneratedSnapshotCapabilityOwnership(t *testing.T) {
	capabilities := &executionmanifest.ExecutionCapabilitySnapshot{TargetKind: "sandbox", TargetID: "runner-image", ObservedAt: time.Now(), ManifestVersion: executionmanifest.APIVersion, Platform: "linux/amd64", Evidence: "declared", Profile: executionmanifest.ExecutionProfileCapabilities{ID: "coding", Revision: "revision", RuntimeID: "claude", SupportedRuntimeIDs: []string{"pi"}, ModelSource: executionmanifest.ModelSourcePlatform, Unattended: true}, Features: executionmanifest.ExecutionFeatures{Skills: "supported", MCP: "supported", Subagents: "supported", SystemEnvironment: "supported"}}
	capabilities.Seal()
	service, err := flowplanner.New(flowplanner.Config{Agent: proposalAgent{proposal: flowplanner.Proposal{Source: flowplanner.Source{Kind: flowplanner.SourceGenerated}, Explanation: "task plan", Confidence: 0.9, Risk: flowplanner.RiskLow, WorkNodes: generatedSnapshot(t, false).WorkNodes}}})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := service.Plan(t.Context(), flowplanner.Request{TaskID: "task-capabilities", WorkspaceID: "payments", Intent: "repair retries", Revision: 1, Policy: flowplanner.CapabilityPolicy{Models: []string{"coding"}, ExecutionCapabilities: capabilities}})
	if err != nil {
		t.Fatal(err)
	}
	registry := NewMemory()
	saved, err := registry.SaveGenerated(t.Context(), snapshot)
	if err != nil {
		t.Fatal(err)
	}
	snapshot.ExecutionCapabilities.Profile.ID = "caller-mutation"
	saved.Snapshot.ExecutionCapabilities.Profile.SupportedRuntimeIDs[0] = "returned-mutation"
	got, err := registry.GetGenerated(t.Context(), snapshot.WorkspaceID, snapshot.TaskID, snapshot.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if got.Snapshot.ExecutionCapabilities.Profile.ID != "coding" || got.Snapshot.ExecutionCapabilities.Profile.SupportedRuntimeIDs[0] != "pi" || flowplanner.VerifySnapshotDigest(got.Snapshot) != nil {
		t.Fatalf("persisted capabilities mutated: %#v", got)
	}
	got.Snapshot.ExecutionCapabilities.Profile.ID = "read-mutation"
	again, err := registry.GetGenerated(t.Context(), snapshot.WorkspaceID, snapshot.TaskID, snapshot.Revision)
	if err != nil || flowplanner.VerifySnapshotDigest(again.Snapshot) != nil {
		t.Fatalf("read aliases stored snapshot: %v", err)
	}
}
