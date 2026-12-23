package automation

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
)

func TestRunJSONRoundTrip(t *testing.T) {
	run := Run{
		ID:           "r1",
		Status:       StatusWaiting,
		Environment:  &RunEnvironment{EnvironmentID: "a"},
		Environments: map[string]RunEnvironment{"b": {EnvironmentID: "b"}},
		Trial:        true,
		ActiveMillis: 1200,
		Nodes:        []NodeResult{{ID: "n", Usage: &Usage{InputTokens: 1, CostKnown: true}}},
	}
	data, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	var got Run
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(run, got) {
		t.Fatalf("round trip mismatch: %+v", got)
	}
}

func TestRunOmitsEmptyNewFields(t *testing.T) {
	data, err := json.Marshal(Run{ID: "r1", Nodes: []NodeResult{{ID: "n"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"environments", "trial", "activeMillis", "usage"} {
		if json.Valid(data) && containsKey(data, key) {
			t.Fatalf("empty field %q must be omitted: %s", key, data)
		}
	}
	data, _ = json.Marshal(ExecuteRequest{RunID: "r1"})
	if containsKey(data, "environments") || containsKey(data, "approved") {
		t.Fatalf("empty request fields must be omitted: %s", data)
	}
}

func containsKey(data []byte, key string) bool {
	var walk func(any) bool
	walk = func(v any) bool {
		switch x := v.(type) {
		case map[string]any:
			for k, c := range x {
				if k == key || walk(c) {
					return true
				}
			}
		case []any:
			return slices.ContainsFunc(x, walk)
		}
		return false
	}
	var v any
	_ = json.Unmarshal(data, &v)
	return walk(v)
}

func TestEnvironmentSnapshotDoesNotBorrowAnotherEnvironment(t *testing.T) {
	run := Run{Environment: &RunEnvironment{EnvironmentID: "default"}, Environments: map[string]RunEnvironment{"b": {EnvironmentID: "b"}}}
	if got := run.EnvironmentSnapshot("anything"); got != nil {
		t.Fatalf("borrowed default: %+v", got)
	}
	if got := run.EnvironmentSnapshot("b"); got == nil || got.EnvironmentID != "b" {
		t.Fatalf("missing exact snapshot: %+v", got)
	}
}

func TestTotalUsageSums(t *testing.T) {
	if (Run{Nodes: []NodeResult{{ID: "a"}}}).TotalUsage() != nil {
		t.Fatal("no usage must give nil")
	}
	run := Run{Nodes: []NodeResult{
		{Usage: &Usage{InputTokens: 10, OutputTokens: 2, CostMicros: 5, CostKnown: true}},
		{},
		{Usage: &Usage{InputTokens: 1, OutputTokens: 3, CostMicros: 7, CostKnown: true}},
	}}
	want := Usage{InputTokens: 11, OutputTokens: 5, CostMicros: 12, CostKnown: true}
	if got := run.TotalUsage(); got == nil || *got != want {
		t.Fatalf("got %+v want %+v", got, want)
	}
	run.Nodes[2].Usage.CostKnown = false
	if got := run.TotalUsage(); got.CostKnown {
		t.Fatal("unknown cost must propagate")
	}
}
