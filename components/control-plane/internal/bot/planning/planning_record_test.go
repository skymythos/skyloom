package flowplanner

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
)

func TestPlanningRecordPersistsInSnapshotAndProtectsDigest(t *testing.T) {
	proposal := validProposal()
	proposal.Planning = planningRecordFixture()
	service, err := New(Config{Agent: &fakeAgent{proposal: proposal}})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := service.Plan(t.Context(), Request{TaskID: "task-123", WorkspaceID: "payments", Intent: "retry", Revision: 1, Policy: CapabilityPolicy{Models: []string{"coding"}, Skills: []string{"codegraph", "tdd"}, MCP: []string{"issues"}}})
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Planning == nil || !reflect.DeepEqual(snapshot.Planning, proposal.Planning) {
		t.Fatalf("snapshot planning = %#v, want %#v", snapshot.Planning, proposal.Planning)
	}
	proposal.Planning.Analysis.Constraints[0] = "mutated after plan"
	if snapshot.Planning.Analysis.Constraints[0] == "mutated after plan" {
		t.Fatal("Plan retained proposal planning ownership")
	}
	proposalJSON, err := json.Marshal(proposal)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(proposalJSON), "planning") {
		t.Fatalf("untrusted Proposal JSON exposed server planning record: %s", proposalJSON)
	}

	content, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	var restored Snapshot
	if err := json.Unmarshal(content, &restored); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(restored.Planning, snapshot.Planning) {
		t.Fatalf("planning JSON round trip = %#v, want %#v", restored.Planning, snapshot.Planning)
	}
	if err := VerifySnapshotDigest(restored); err != nil {
		t.Fatalf("VerifySnapshotDigest(round trip) error = %v", err)
	}
	restored.Planning.Decision.Reason = "tampered"
	if err := VerifySnapshotDigest(restored); !errors.Is(err, ErrInvalidProposal) {
		t.Fatalf("VerifySnapshotDigest(tampered planning) error = %v", err)
	}
}

func TestNilPlanningKeepsLegacySnapshotJSONAndDigest(t *testing.T) {
	snapshot := Snapshot{SchemaVersion: SchemaVersion, ID: "generated:legacy:r1", TaskID: "legacy", WorkspaceID: "w", Revision: 1, Source: Source{Kind: SourceGenerated}, WorkNodes: []flowspec.WorkNode{}}
	content, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	wantJSON := `{"schemaVersion":"fusion.io/v1alpha1","id":"generated:legacy:r1","taskId":"legacy","workspaceId":"w","revision":1,"source":{"kind":"generated"},"explanation":"","confidence":0,"risk":"","approvalRequired":false,"worknodes":[]}`
	if string(content) != wantJSON {
		t.Fatalf("legacy snapshot JSON = %s, want %s", content, wantJSON)
	}
	if strings.Contains(string(content), `"planning"`) {
		t.Fatalf("nil planning changed legacy snapshot JSON: %s", content)
	}
	digest, err := snapshotDigest(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if digest != "1e5e97e913cbff0b0ef171661b2be990df63929c684d71eee245204c749a5df7" {
		t.Fatalf("legacy digest = %s", digest)
	}
}

func TestClonePlanningRecordIsolatesNestedValues(t *testing.T) {
	record := planningRecordFixture()
	clone := ClonePlanningRecord(record)
	clone.Analysis.Deliverables[0] = "changed"
	clone.Decision.Assessments[0].Reason = "changed"
	clone.Decision.Selected.Name = "changed"
	if record.Analysis.Deliverables[0] == "changed" || record.Decision.Assessments[0].Reason == "changed" || record.Decision.Selected.Name == "changed" {
		t.Fatalf("ClonePlanningRecord retained nested ownership: %#v", record)
	}
	if ClonePlanningRecord(nil) != nil {
		t.Fatal("ClonePlanningRecord(nil) must remain nil")
	}
}

func planningRecordFixture() *PlanningRecord {
	selected := PlanningAssetReference{Kind: PlanningAssetFlow, Name: "payment-retry", Version: "1.2.3", Digest: strings.Repeat("c", 64)}
	return &PlanningRecord{
		Analysis: TaskAnalysis{Objective: "repair payment retries", Constraints: []string{"preserve idempotency"}, Deliverables: []string{"patch"}, AcceptanceCriteria: []string{"retries succeed"}, SearchQuery: "payment retry"},
		Decision: FlowDecision{Mode: "reuse", Selected: &selected, Assessments: []FlowAssessment{{Reference: selected, Suitable: true, Reason: "covers the requested retry path"}}, Reason: "published Flow exactly covers the task", Confidence: 0.92, Risk: RiskLow},
	}
}

func TestPlanningRecordClonePreservesEmptyArrayShape(t *testing.T) {
	record := &PlanningRecord{Analysis: TaskAnalysis{Constraints: []string{}, Deliverables: []string{}, AcceptanceCriteria: []string{}}, Decision: FlowDecision{Assessments: []FlowAssessment{}}}
	before, _ := json.Marshal(record)
	after, _ := json.Marshal(ClonePlanningRecord(record))
	if string(before) != string(after) {
		t.Fatalf("clone changed empty arrays: %s -> %s", before, after)
	}
}
