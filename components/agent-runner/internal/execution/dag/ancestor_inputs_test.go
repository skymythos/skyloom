package dagrun_test

import (
	"context"
	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	"os"
	"testing"
)

func TestRunnerConsumesAncestorWithoutDirectEdge(t *testing.T) {
	flow := dagrun.Flow{WorkNodes: []dagrun.Stage{
		{ID: "a", Outputs: []string{"a.report"}},
		{ID: "b", DependsOn: []string{"a"}, Outputs: []string{"b.report"}},
		{ID: "c", DependsOn: []string{"b"}, Inputs: []string{"a.report"}, Outputs: []string{"c.report"}},
	}}
	executor := newBarrierExecutor()
	snapshot, err := dagrun.NewRunner(executor).Run(context.Background(), dagrun.RunRequest{TaskID: "ancestor-input", Flow: flow, RootDir: t.TempDir()})
	if err != nil || snapshot.Status != dagrun.TaskCompleted {
		t.Fatalf("run = %s, %v", snapshot.Status, err)
	}
	inputs := executor.inputsFor("c")
	if len(inputs) != 1 || inputs[0].ProducerStage != "a" || len(inputs[0].SHA256) != 64 {
		t.Fatalf("wrong input: %+v", inputs)
	}
	content, readErr := os.ReadFile(inputs[0].Path)
	if readErr != nil || string(content) != "demo output for a\n" {
		t.Fatalf("ancestor artifact content = %q, %v", content, readErr)
	}
	if len(snapshot.WorkNodes[2].DependsOn) != 1 || snapshot.WorkNodes[2].DependsOn[0] != "b" {
		t.Fatal("added redundant edge")
	}
}

func TestRunnerRejectsArtifactWithoutAncestorOrder(t *testing.T) {
	for _, input := range []string{"a.report", "c.report"} {
		flow := dagrun.Flow{WorkNodes: []dagrun.Stage{{ID: "a", Outputs: []string{"a.report"}}, {ID: "c", Inputs: []string{input}, Outputs: []string{"c.report"}}}}
		executor := newBarrierExecutor()
		_, err := dagrun.NewRunner(executor).Run(context.Background(), dagrun.RunRequest{TaskID: "unordered-input", Flow: flow, RootDir: t.TempDir()})
		if err == nil {
			t.Fatalf("accepted unordered/self input %q", input)
		}
		if len(executor.requests) != 0 {
			t.Fatal("invalid graph started executing")
		}
	}
}
