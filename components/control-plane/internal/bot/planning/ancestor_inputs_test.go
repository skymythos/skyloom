package flowplanner

import (
	"reflect"
	"testing"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
)

func TestProposalAcceptsAncestorInputWithoutAddingEdge(t *testing.T) {
	proposal := diagnosticProposal()
	proposal.WorkNodes = append(proposal.WorkNodes, flowspec.WorkNode{ID: "deliver", Title: "Deliver", Kind: flowspec.WorkNodeGenerated, Prompt: "Deliver", Model: "coding", DependsOn: []string{"review"}, Inputs: []string{"implement.patch", "review.report"}, Outputs: []string{"result"}})
	nodes, err := normalizeAndValidateProposal(proposal, CapabilityPolicy{Models: []string{"coding"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, node := range nodes {
		if node.ID == "deliver" && !reflect.DeepEqual(node.DependsOn, []string{"review"}) {
			t.Fatalf("input silently added an edge: %v", node.DependsOn)
		}
	}
	for _, input := range []string{"deliver.result", "implement.missing", "missing.report"} {
		proposal.WorkNodes[2].Inputs = []string{input}
		if _, err := normalizeAndValidateProposal(proposal, CapabilityPolicy{Models: []string{"coding"}}, nil); err == nil {
			t.Fatalf("accepted %q", input)
		}
	}
	proposal.WorkNodes[2].DependsOn = nil
	proposal.WorkNodes[2].Inputs = []string{"implement.patch"}
	if _, err := normalizeAndValidateProposal(proposal, CapabilityPolicy{Models: []string{"coding"}}, nil); err == nil {
		t.Fatal("accepted input with no scheduling path")
	}
}
