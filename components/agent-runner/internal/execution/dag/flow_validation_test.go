package dagrun

import (
	"strings"
	"testing"
)

func TestValidateFlowAcceptsFrozenDAG(t *testing.T) {
	flow := Flow{WorkNodes: []Stage{
		{ID: "plan", Outputs: []string{"plan.result"}},
		{ID: "implement", DependsOn: []string{"plan"}, Inputs: []string{"plan.result", "task.request"}, Outputs: []string{"implement.patch"}},
	}}
	if err := ValidateFlow(flow); err != nil {
		t.Fatalf("ValidateFlow() error = %v", err)
	}
}

func TestValidateFlowRejectsCycleBeforeExecution(t *testing.T) {
	flow := Flow{WorkNodes: []Stage{
		{ID: "a", DependsOn: []string{"b"}, Outputs: []string{"a.out"}},
		{ID: "b", DependsOn: []string{"a"}, Outputs: []string{"b.out"}},
	}}
	if err := ValidateFlow(flow); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("ValidateFlow() error = %v, want cycle", err)
	}
}

func TestValidateFlowRejectsUnknownArtifact(t *testing.T) {
	flow := Flow{WorkNodes: []Stage{{ID: "a", Inputs: []string{"missing.out"}, Outputs: []string{"a.out"}}}}
	if err := ValidateFlow(flow); err == nil || !strings.Contains(err.Error(), "unknown artifact") {
		t.Fatalf("ValidateFlow() error = %v, want unknown artifact", err)
	}
}

func TestFlowCloneDoesNotShareCollections(t *testing.T) {
	original := Flow{WorkNodes: []Stage{{
		ID: "a", DependsOn: []string{"dependency"}, Outputs: []string{"a.out"},
		UnitGate: &UnitGate{Command: "go", Args: []string{"test", "./..."}},
	}}}
	cloned := original.Clone()
	cloned.WorkNodes[0].Outputs[0] = "changed"
	cloned.WorkNodes[0].UnitGate.Args[0] = "changed"
	if original.WorkNodes[0].Outputs[0] != "a.out" || original.WorkNodes[0].UnitGate.Args[0] != "test" {
		t.Fatal("Clone() retained shared stage collections")
	}
}
