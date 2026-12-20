package v1alpha1

import (
	"reflect"
	"testing"
)

func TestArtifactDependencyReachability(t *testing.T) {
	dependencies := map[string][]string{"a": nil, "b": {"a"}, "c": {"b"}, "d": {"a"}, "join": {"c", "d"}, "other": nil}
	producers := map[string]string{"a.report": "a", "c.report": "c", "join.report": "join", "other.report": "other"}
	for _, test := range []struct {
		consumer, input string
		valid           bool
	}{
		{"b", "a.report", true}, {"c", "a.report", true}, {"join", "a.report", true},
		{"a", "a.report", false}, {"c", "other.report", false}, {"c", "join.report", false},
		{"c", "a.missing", false}, {"c", "task.", false}, {"c", "task.input", true},
	} {
		if err := ValidateArtifactInput(dependencies, producers, test.consumer, test.input); (err == nil) != test.valid {
			t.Errorf("%s reads %s: %v", test.consumer, test.input, err)
		}
	}
	if !reflect.DeepEqual(dependencies["c"], []string{"b"}) {
		t.Fatal("validation mutated direct dependencies")
	}
	// 候选尚含环时，输入诊断也必须终止；图本身的环由独立检查拒绝。
	dependencies["a"] = []string{"c"}
	if err := ValidateArtifactInput(dependencies, producers, "c", "other.report"); err == nil {
		t.Fatal("cycle granted access to an unrelated producer")
	}
}

func TestArtifactNameMatchesRuntimePath(t *testing.T) {
	for _, test := range []struct {
		output StageOutput
		want   string
	}{
		{StageOutput{Name: "report"}, "a.report"},
		{StageOutput{Name: "report", Path: "report.md"}, "report.md"},
		{StageOutput{Name: "report", Path: "  report.md  "}, "report.md"},
	} {
		if got := test.output.ArtifactName("a"); got != test.want {
			t.Fatalf("name=%q want=%q", got, test.want)
		}
	}
}
