package flowplanner

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
)

func TestSnapshotJSONOmitsZeroPolicyForLegacyDigestCompatibility(t *testing.T) {
	content, err := json.Marshal(Snapshot{SchemaVersion: SchemaVersion, ID: "generated:t:r1", TaskID: "t", WorkspaceID: "w", Revision: 1, Source: Source{Kind: SourceGenerated}, WorkNodes: []flowspec.WorkNode{}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(content), `"policy"`) {
		t.Fatalf("zero policy changed canonical snapshot JSON: %s", content)
	}
}

type fakeAgent struct {
	proposal Proposal
	err      error
	request  AgentRequest
}

func (agent *fakeAgent) Propose(_ context.Context, request AgentRequest) (Proposal, error) {
	agent.request = request
	return agent.proposal, agent.err
}

func TestServicePlansCanonicalTaskScopedSnapshot(t *testing.T) {
	agent := &fakeAgent{proposal: validProposal()}
	service, err := New(Config{Agent: agent, MinimumAutoApprovalConfidence: 0.8})
	if err != nil {
		t.Fatal(err)
	}
	request := Request{
		TaskID: "task-123", WorkspaceID: "payments", Intent: "implement payment retries", Revision: 1,
		Policy: CapabilityPolicy{Models: []string{"coding"}, Skills: []string{"tdd", "codegraph"}, MCP: []string{"issues"}},
	}
	snapshot, err := service.Plan(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.SchemaVersion != SchemaVersion || snapshot.ID != "generated:task-123:r1" || snapshot.TaskID != request.TaskID || snapshot.WorkspaceID != request.WorkspaceID || snapshot.Revision != 1 {
		t.Fatalf("snapshot identity = %#v", snapshot)
	}
	if len(snapshot.SHA256) != 64 || snapshot.ApprovalRequired {
		t.Fatalf("snapshot digest/approval = %q/%v", snapshot.SHA256, snapshot.ApprovalRequired)
	}
	if err := VerifySnapshotDigest(snapshot); err != nil {
		t.Fatalf("VerifySnapshotDigest() error = %v", err)
	}
	tampered := snapshot
	tampered.WorkNodes = append([]flowspec.WorkNode(nil), snapshot.WorkNodes...)
	tampered.WorkNodes[0].Title = "Tampered"
	if err := VerifySnapshotDigest(tampered); !errors.Is(err, ErrInvalidProposal) {
		t.Fatalf("VerifySnapshotDigest(tampered) error = %v", err)
	}
	if got := snapshot.WorkNodes[0]; got.ID != "implement" || !got.PromoteChanges {
		t.Fatalf("canonical implementation worknode lost promotion semantics = %#v", got)
	}
	if got := snapshot.WorkNodes[1]; got.ID != "review" || got.PromoteChanges || !reflect.DeepEqual(got.DependsOn, []string{"implement"}) || !reflect.DeepEqual(got.Skills, []string{"codegraph"}) {
		t.Fatalf("canonical review worknode = %#v", got)
	}
}

func TestServiceDigestIgnoresProposalCollectionOrder(t *testing.T) {
	first := validProposal()
	second := validProposal()
	second.WorkNodes[0], second.WorkNodes[1] = second.WorkNodes[1], second.WorkNodes[0]
	second.WorkNodes[0].Skills = []string{"codegraph"}
	second.WorkNodes[1].Skills = []string{"tdd", "codegraph"}
	request := Request{TaskID: "task-123", WorkspaceID: "payments", Intent: "retry", Revision: 1, Policy: CapabilityPolicy{Models: []string{"coding"}, Skills: []string{"codegraph", "tdd"}, MCP: []string{"issues"}}}
	one, _ := New(Config{Agent: &fakeAgent{proposal: first}})
	two, _ := New(Config{Agent: &fakeAgent{proposal: second}})
	oneSnapshot, err := one.Plan(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	twoSnapshot, err := two.Plan(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if oneSnapshot.SHA256 != twoSnapshot.SHA256 || !reflect.DeepEqual(oneSnapshot.WorkNodes, twoSnapshot.WorkNodes) {
		t.Fatalf("canonical snapshots differ:\n%#v\n%#v", oneSnapshot, twoSnapshot)
	}
}

func TestServiceRejectsInvalidDAGAndPolicyExpansion(t *testing.T) {
	tests := []struct {
		name     string
		mutate   func(*Proposal)
		wantErr  error
		contains string
	}{
		{"cycle", func(value *Proposal) { value.WorkNodes[0].DependsOn = []string{"review"} }, ErrInvalidProposal, "cycle"},
		{"unknown dependency", func(value *Proposal) { value.WorkNodes[1].DependsOn = []string{"missing"} }, ErrInvalidProposal, "unknown worknode"},
		{"unapproved model", func(value *Proposal) { value.WorkNodes[0].Model = "unapproved" }, ErrPolicyViolation, "model"},
		{"unapproved skill", func(value *Proposal) { value.WorkNodes[0].Skills = append(value.WorkNodes[0].Skills, "root-shell") }, ErrPolicyViolation, "skill"},
		{"generated worknode without prompt", func(value *Proposal) { value.WorkNodes[0].Prompt = "" }, ErrInvalidProposal, "prompt"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			proposal := validProposal()
			test.mutate(&proposal)
			service, _ := New(Config{Agent: &fakeAgent{proposal: proposal}})
			_, err := service.Plan(t.Context(), Request{TaskID: "task-123", WorkspaceID: "payments", Intent: "retry", Revision: 1, Policy: CapabilityPolicy{Models: []string{"coding"}, Skills: []string{"codegraph", "tdd"}, MCP: []string{"issues"}}})
			if !errors.Is(err, test.wantErr) || !strings.Contains(err.Error(), test.contains) {
				t.Fatalf("Plan() error = %v, want %v containing %q", err, test.wantErr, test.contains)
			}
		})
	}
}

func TestServiceEscalatesHighRiskOrLowConfidence(t *testing.T) {
	for _, test := range []struct {
		name       string
		confidence float64
		risk       RiskLevel
		want       bool
	}{{"ordinary", 0.9, RiskLow, false}, {"low confidence", 0.4, RiskLow, true}, {"high risk", 0.95, RiskHigh, true}} {
		t.Run(test.name, func(t *testing.T) {
			proposal := validProposal()
			proposal.Confidence, proposal.Risk = test.confidence, test.risk
			service, _ := New(Config{Agent: &fakeAgent{proposal: proposal}, MinimumAutoApprovalConfidence: 0.8})
			snapshot, err := service.Plan(t.Context(), Request{TaskID: "task-123", WorkspaceID: "payments", Intent: "retry", Revision: 1, Policy: CapabilityPolicy{Models: []string{"coding"}, Skills: []string{"codegraph", "tdd"}, MCP: []string{"issues"}}})
			if err != nil {
				t.Fatal(err)
			}
			if snapshot.ApprovalRequired != test.want {
				t.Fatalf("ApprovalRequired = %v, want %v", snapshot.ApprovalRequired, test.want)
			}
		})
	}
}

func TestServiceRecordsGeneratedAdaptationSource(t *testing.T) {
	proposal := validProposal()
	proposal.Source = Source{Kind: SourceGenerated, FlowID: "feature-delivery", Version: "1.4.2", Digest: strings.Repeat("b", 64)}
	service, _ := New(Config{Agent: &fakeAgent{proposal: proposal}})
	snapshot, err := service.Plan(t.Context(), Request{TaskID: "task-123", WorkspaceID: "payments", Intent: "adapt", Revision: 1, Policy: CapabilityPolicy{Models: []string{"coding"}, Skills: []string{"codegraph", "tdd"}, MCP: []string{"issues"}}})
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Source != proposal.Source {
		t.Fatalf("snapshot source = %#v, want %#v", snapshot.Source, proposal.Source)
	}
}

func validProposal() Proposal {
	return Proposal{
		Source: Source{Kind: SourceGenerated}, Explanation: "No published flow covers the requested change.", Confidence: 0.9, Risk: RiskLow,
		WorkNodes: []flowspec.WorkNode{
			{ID: "implement", Title: "Implement", Kind: flowspec.WorkNodeGenerated, Prompt: "Implement the requested change.", Model: "coding", Outputs: []string{"patch"}, PromoteChanges: true, Skills: []string{"tdd", "codegraph"}, MCP: []string{"issues"}},
			{ID: "review", Title: "Review", Kind: flowspec.WorkNodeTemplate, Template: &flowspec.WorkNodeReference{Name: "independent-review", Version: "1.8.0", Digest: strings.Repeat("a", 64)}, Model: "coding", DependsOn: []string{"implement"}, Inputs: []string{"implement.patch"}, Outputs: []string{"review"}, Skills: []string{"codegraph"}},
		},
	}
}
