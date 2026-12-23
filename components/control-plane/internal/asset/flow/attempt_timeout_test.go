package flowregistry

import (
	"testing"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

func TestFlowAuthoringPreservesOptionalAttemptTimeout(t *testing.T) {
	for _, tc := range []struct {
		timeout string
		valid   bool
	}{{"", true}, {"PT2H", true}, {"PT0S", false}, {"45m", false}} {
		t.Run(tc.timeout, func(t *testing.T) {
			spec := Spec{Title: "Delivery", WorkNodes: []flowspec.WorkNode{{ID: "code", Title: "Implement", Kind: flowspec.WorkNodeGenerated, Model: "coding", Outputs: []string{"patch"}, AttemptBudget: executionmanifest.AttemptBudget{Timeout: tc.timeout}}}}
			if got := ValidateSpec(spec); got != tc.valid {
				t.Fatalf("timeout %q: valid = %v", tc.timeout, got)
			}
		})
	}
}
