package flowplanner

import (
	"slices"
	"testing"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
)

func TestNormalizeAndValidateProposalMCPAllowedTools(t *testing.T) {
	policy := CapabilityPolicy{
		Models: []string{"gateway/gpt-5"},
		MCP:    []string{"github@1.0.0", "slack@1.0.0"},
	}
	validProposal := Proposal{
		Source:      Source{Kind: SourceGenerated},
		Explanation: "ok",
		Confidence:  0.9,
		Risk:        RiskLow,
		WorkNodes: []flowspec.WorkNode{{
			ID:      "step-1",
			Title:   "Step 1",
			Kind:    flowspec.WorkNodeGenerated,
			Prompt:  "Run check",
			Model:   "gateway/gpt-5",
			Outputs: []string{"result"},
			MCP:     []string{"github@1.0.0", "slack@1.0.0"},
			MCPAllowedTools: map[string][]string{
				"github@1.0.0": {"get_issue"},
				"slack@1.0.0":  {},
			},
		}},
	}
	worknodes, err := normalizeAndValidateProposal(validProposal, policy, nil)
	if err != nil {
		t.Fatalf("normalizeAndValidateProposal failed: %v", err)
	}
	if !slices.Equal(worknodes[0].MCPAllowedTools["github@1.0.0"], []string{"get_issue"}) {
		t.Fatalf("expected preserved whitelist, got %#v", worknodes[0].MCPAllowedTools)
	}
	if empty, exists := worknodes[0].MCPAllowedTools["slack@1.0.0"]; !exists || empty == nil || len(empty) != 0 {
		t.Fatalf("expected explicit empty slice preserved, got exists=%v val=%#v", exists, empty)
	}

	invalidProposal := validProposal
	invalidProposal.WorkNodes = []flowspec.WorkNode{{
		ID:      "step-1",
		Title:   "Step 1",
		Kind:    flowspec.WorkNodeGenerated,
		Prompt:  "Run check",
		Model:   "gateway/gpt-5",
		Outputs: []string{"result"},
		MCP:     []string{"github@1.0.0"},
		MCPAllowedTools: map[string][]string{
			"slack@1.0.0": {"post_message"},
		},
	}}
	if _, err := normalizeAndValidateProposal(invalidProposal, policy, nil); err == nil {
		t.Fatal("expected error for mcpAllowedTools key absent from node MCP list")
	}
}
