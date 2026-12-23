package flowdesign

import (
	"testing"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
)

func TestExtractEmployeeNodeKeepsSourceAndIndependentReference(t *testing.T) {
	node := flowspec.WorkNode{Title: "Review", Kind: flowspec.WorkNodeGenerated, Employee: &flowspec.EmployeeReference{ID: "employee"}, Outputs: []string{"report"}}
	spec := extractedSpec(node, Provenance{FlowName: "flow", FlowRevision: 1, NodeID: "review", Digest: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"})
	if err := stageregistry.ValidateSpec(spec); err != nil || spec.Employee == nil || spec.Employee.ID != "employee" || spec.Prompt != "" || spec.Model != "" {
		t.Fatalf("employee extraction = %#v, %v", spec, err)
	}
	spec.Employee.ID = "modified"
	if node.Employee.ID != "employee" || !sensitive(node) {
		t.Fatal("source changed or employee selection skipped high-risk confirmation")
	}
}
