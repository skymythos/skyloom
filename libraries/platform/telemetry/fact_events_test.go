package observability

import (
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
	"testing"
	"time"
)

func TestObservationFactsPreserveCallIdentityAndIgnoreParentTotals(t *testing.T) {
	at := time.Now().UTC()
	snapshot := SnapshotView{WorkspaceID: "w", TaskID: "task", ModelID: "model"}
	events := []EventView{{Type: "task.completed", InputTokens: 9999, At: at}, {Type: "session.usage", Seq: 1, SessionID: "agent", Attempt: 1, At: at, InputTokens: 10, UnclassifiedTokens: 2, Cost: llmcost.Breakdown{Available: true, TotalUSD: .000007}}, {Type: "session.tool.started", ToolCallID: "tool", At: at}, {Type: "session.turn.started", At: at}}
	first, second := ObservationFacts(snapshot, events), ObservationFacts(snapshot, events)
	if len(first) != 3 || first[0].ID != second[0].ID || first[0].InputTokens != 10 || first[0].CostMicros != 7 || first[0].CostKnown || first[0].ModelID != "model" || first[1].Quantity != 1 || first[2].Quantity != 1 {
		t.Fatalf("invalid facts: %+v", first)
	}
	events[1].Attempt = 2
	if ObservationFacts(snapshot, events)[0].ID == first[0].ID {
		t.Fatal("new attempt reused billed identity")
	}
}

func TestPlanningFactsUseFrozenPerCallPricing(t *testing.T) {
	call := PlanningCall{WorkspaceID: "w", TaskID: "task", Phase: "plan", ModelID: "m", CallID: "id", StartedAt: time.Now().UTC(), EndedAt: time.Now().UTC(), InputTokens: 100, OutputTokens: 10, CacheReadTokens: 20, Pricing: llmcost.Freeze("release", llmcost.Prices{Input: 1, CacheRead: 1, Output: 2})}
	facts, err := PlanningFacts(call)
	if err != nil || len(facts) != 1 || facts[0].InputTokens != 80 || facts[0].CostMicros != 120 || !facts[0].CostKnown || facts[0].PriceReleaseID != "release" {
		t.Fatalf("planning=%+v %v", facts, err)
	}
	call.Kind, call.ToolName = "tool", "search"
	facts, err = PlanningFacts(call)
	if err != nil || facts[0].Kind != "tool" || facts[0].Quantity != 1 {
		t.Fatalf("tool=%+v %v", facts, err)
	}
	call.InputTokens = -1
	if _, err = PlanningFacts(call); err == nil {
		t.Fatal("negative usage accepted")
	}
}

func TestFactSummaryRejectsMalformedStorageAmounts(t *testing.T) {
	row := map[string]string{}
	for _, key := range []string{"input_tokens", "output_tokens", "unclassified_tokens", "reasoning_tokens", "cache_read_tokens", "cache_write_tokens", "cost_micros", "calls", "turns", "tool_calls"} {
		row[key] = "0"
	}
	row["active_millis"] = "invalid"
	if _, err := factSummary(row); err == nil {
		t.Fatal("invalid duration accepted")
	}
	row["active_millis"] = "-1"
	if _, err := factSummary(row); err == nil {
		t.Fatal("negative duration accepted")
	}
	row["active_millis"] = "0"
	row["input_tokens"] = "-1"
	if _, err := factSummary(row); err == nil {
		t.Fatal("negative tokens accepted")
	}
}
