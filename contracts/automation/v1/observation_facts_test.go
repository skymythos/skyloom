package automation

import (
	"reflect"
	"testing"
	"time"

	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
)

func TestLegacyObservationFactsPreservesOnlyUnrecordedNodeUsage(t *testing.T) {
	started := time.Date(2026, 11, 2, 1, 0, 0, 0, time.UTC)
	run := Run{ID: "run", WorkspaceID: "workspace", CreatedAt: started, Nodes: []NodeResult{
		{ID: "legacy", Model: "original-model", Usage: &Usage{InputTokens: 42, OutputTokens: 7, CostMicros: 19, CostKnown: true}},
		{ID: "direct", Usage: &Usage{InputTokens: 100}},
		{ID: "fallback", Usage: &Usage{InputTokens: 200}},
		{ID: "baseline", Usage: &Usage{InputTokens: 300}},
		{ID: "empty"},
	}}
	recorded := []observation.Fact{{Kind: "usage", NodeID: "direct"}, {Kind: "fallback_usage", NodeID: "fallback"}, {Kind: "baseline_usage", NodeID: "baseline"}, {Kind: "turn", NodeID: "legacy"}}
	facts := LegacyObservationFacts(run, recorded)
	want := []observation.Fact{{ID: "baseline/node/legacy", Kind: "baseline_usage", NodeID: "legacy", WorkspaceID: "workspace", ExecutionID: "run", At: started, ModelID: "original-model", InputTokens: 42, OutputTokens: 7, CostMicros: 19, CostKnown: true, UsageKnown: true, CostSource: "legacy_execution"}}
	if !reflect.DeepEqual(facts, want) {
		t.Fatalf("legacy upgrade lost or duplicated usage: got %+v, want %+v", facts, want)
	}
	if got := LegacyObservationFacts(run, append(recorded, facts...)); len(got) != 0 {
		t.Fatalf("repeated upgrade emitted another baseline: %+v", got)
	}
}
