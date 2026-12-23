package flowcatalog

import (
	"testing"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
)

func TestEmployeeSourceHydratesFromExactPublishedWorkNode(t *testing.T) {
	release := stageregistry.Release{Version: "1.0.0", Digest: "fixed", Spec: stageregistry.Spec{Title: "Review", UnitGate: "review", Employee: &flowspec.EmployeeReference{ID: "published-employee"}}}
	node := flowspec.WorkNode{ID: "review", Kind: flowspec.WorkNodeTemplate, Template: &flowspec.WorkNodeReference{Name: "review", Version: "1.0.0", Digest: "fixed"}, Prompt: "injected", Model: "injected", Skills: []string{"injected"}, Employee: &flowspec.EmployeeReference{ID: "injected"}}
	definitions := []stageregistry.Definition{{Name: "review", Releases: []stageregistry.Release{release}}}
	resolved, err := resolveFlowWorkNodes([]flowspec.WorkNode{node}, definitions, "w")
	if err != nil {
		t.Fatal(err)
	}
	got := resolved[0]
	if got.Employee.ID != "published-employee" || got.Prompt != "" || got.Model != "" || len(got.Skills) != 0 {
		t.Fatalf("hydration kept local overrides: %#v", got)
	}
	got.Employee.ID = "modified"
	if release.Spec.Employee.ID != "published-employee" {
		t.Fatal("hydration aliases immutable release")
	}
	copy := cloneStages([]flowspec.WorkNode{node})
	copy[0].Employee.ID = "modified"
	if node.Employee.ID != "injected" {
		t.Fatal("catalog clone aliases source employee")
	}
}
