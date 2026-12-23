package flowplanner

import "testing"

func TestPlanningPreservesOptionalTimeoutAndRejectsInvalidValues(t *testing.T) {
	for _, tc := range []struct {
		timeout string
		valid   bool
	}{{"", true}, {"PT2H", true}, {"PT0S", false}, {"45 min", false}, {"-1", false}} {
		t.Run(tc.timeout, func(t *testing.T) {
			proposal := validProposal()
			proposal.WorkNodes[0].AttemptBudget.Timeout = tc.timeout
			policy := CapabilityPolicy{Models: []string{"coding"}, Skills: []string{"tdd", "codegraph"}, MCP: []string{"issues"}}
			nodes, err := normalizeAndValidateProposal(proposal, policy, nil)
			if (err == nil) != tc.valid {
				t.Fatalf("timeout %q: planning error = %v", tc.timeout, err)
			}
			if tc.valid {
				for _, node := range nodes {
					if node.ID == proposal.WorkNodes[0].ID && node.AttemptBudget.Timeout != tc.timeout {
						t.Fatalf("planning changed timeout to %q", node.AttemptBudget.Timeout)
					}
				}
			}
		})
	}
}
