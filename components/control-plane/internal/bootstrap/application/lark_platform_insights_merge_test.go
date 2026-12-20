package application

import (
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

func TestAssistantInsightsMergePreservesConfirmedOperationIdentity(t *testing.T) {
	t.Parallel()
	previous := &imgateway.AssistantInsights{Activities: []imgateway.AssistantActivityView{{ID: "confirmed-operation:stable", Kind: "tool", State: "completed"}}}
	current := &imgateway.AssistantInsights{Activities: []imgateway.AssistantActivityView{{ID: "model-1", Kind: "model", State: "started"}}}
	merged := mergeAssistantInsights(previous, current)
	if merged.Activities[0].ID != "confirmed-operation:stable" || merged.Activities[1].ID != "activity-2" {
		t.Fatalf("activity identity=%#v", merged.Activities)
	}
}

func TestAssistantInsightsMergeActivePhasesAndLatestContext(t *testing.T) {
	t.Parallel()
	previous := &imgateway.AssistantInsights{Model: "frozen-model", ThinkingSummary: "old resources", ModelCalls: 1,
		ElapsedMillis: assistantPositive(10), ModelMillis: assistantPositive(4), ToolMillis: assistantPositive(6),
		Tokens:     &imgateway.AssistantTokenUsage{Input: assistantPositive(80), Output: assistantPositive(10), CacheRead: assistantPositive(20)},
		Context:    &imgateway.AssistantContextUsage{UsedTokens: assistantPositive(80)},
		Activities: []imgateway.AssistantActivityView{{ID: "same-call", Name: "prepare", ElapsedMillis: assistantPositive(4)}},
		Cost:       &llmcost.Breakdown{Status: llmcost.StatusComplete, Available: true, Source: "catalog_inferred", InputUSD: .1, TotalUSD: .1}}
	current := &imgateway.AssistantInsights{ThinkingSummary: "new resource summary", ModelCalls: 2,
		ElapsedMillis: assistantPositive(20), ModelMillis: assistantPositive(9),
		Tokens:     &imgateway.AssistantTokenUsage{Input: assistantPositive(30), Output: assistantPositive(5), Reasoning: assistantPositive(2)},
		Context:    &imgateway.AssistantContextUsage{UsedTokens: assistantPositive(30), CapacityTokens: assistantPositive(1000)},
		Activities: []imgateway.AssistantActivityView{{ID: "same-call", Name: "report"}},
		Cost:       &llmcost.Breakdown{Status: llmcost.StatusPartial, Source: "catalog_inferred", OutputUSD: .2, TotalUSD: .2, MissingPrices: []string{"cacheWrite"}, Reason: "missing_prices"}}
	got := mergeAssistantInsights(previous, current)
	if got.Model != "frozen-model" || got.ModelCalls != 3 || *got.ElapsedMillis != 30 || *got.ModelMillis != 13 || *got.ToolMillis != 6 {
		t.Fatalf("active phase totals: %+v", got)
	}
	if *got.Tokens.Input != 110 || *got.Tokens.Output != 15 || *got.Tokens.CacheRead != 20 || *got.Tokens.Reasoning != 2 || got.Tokens.CacheWrite != nil {
		t.Fatalf("token evidence: %+v", got.Tokens)
	}
	if *got.Context.UsedTokens != 30 || got.ThinkingSummary != "new resource summary" || got.Cost.Status != llmcost.StatusPartial || got.Cost.Available {
		t.Fatalf("latest phase and cost: %+v", got)
	}
	if got.Cost.InputUSD != .1 || got.Cost.OutputUSD != .2 || len(got.Cost.MissingPrices) != 1 || got.Activities[0].ID == got.Activities[1].ID {
		t.Fatalf("cost and activity merge: %+v", got)
	}
	*got.Tokens.Input = -1
	*got.Context.UsedTokens = -1
	*got.Activities[0].ElapsedMillis = -1
	got.Cost.MissingPrices[0] = "mutated"
	if *previous.Tokens.Input != 80 || *current.Tokens.Input != 30 || *current.Context.UsedTokens != 30 || *previous.Activities[0].ElapsedMillis != 4 || current.Cost.MissingPrices[0] != "cacheWrite" {
		t.Fatal("merged result aliases source")
	}
}

func TestAssistantInsightsMergeDoesNotKeepPreviousContextOrThinking(t *testing.T) {
	t.Parallel()
	previous := &imgateway.AssistantInsights{ThinkingSummary: "old confidential resources",
		Context: &imgateway.AssistantContextUsage{UsedTokens: assistantPositive(100)},
		Tokens:  &imgateway.AssistantTokenUsage{Input: assistantPositive(100)}}
	got := mergeAssistantInsights(previous, &imgateway.AssistantInsights{})
	if got.Context != nil || got.ThinkingSummary != "" || *got.Tokens.Input != 100 || got.ElapsedMillis != nil || got.Cost != nil {
		t.Fatalf("stale fields or fabricated zero: %+v", got)
	}
	got = mergeAssistantInsights(&imgateway.AssistantInsights{}, &imgateway.AssistantInsights{})
	if got.Tokens != nil || got.Context != nil || got.ModelMillis != nil || got.ToolMillis != nil {
		t.Fatalf("no evidence became zero: %+v", got)
	}
}

func TestAssistantInsightsMergeNilInputsDeepCopy(t *testing.T) {
	t.Parallel()
	if mergeAssistantInsights(nil, nil) != nil {
		t.Fatal("nil inputs fabricated view")
	}
	view := &imgateway.AssistantInsights{ElapsedMillis: assistantPositive(4), Tokens: &imgateway.AssistantTokenUsage{Output: assistantPositive(3)},
		Context: &imgateway.AssistantContextUsage{CapacityTokens: assistantPositive(10), Breakdown: []imgateway.AssistantContextBucket{{Name: "actual", Tokens: 1}}},
		Cost:    &llmcost.Breakdown{MissingPrices: []string{"input"}}, Activities: []imgateway.AssistantActivityView{{ElapsedMillis: assistantPositive(2)}}}
	for _, got := range []*imgateway.AssistantInsights{mergeAssistantInsights(nil, view), mergeAssistantInsights(view, nil)} {
		*got.ElapsedMillis = -1
		*got.Tokens.Output = -1
		got.Context.Breakdown[0].Name = "changed"
		got.Cost.MissingPrices[0] = "changed"
		*got.Activities[0].ElapsedMillis = -1
	}
	if *view.ElapsedMillis != 4 || *view.Tokens.Output != 3 || view.Context.Breakdown[0].Name != "actual" || view.Cost.MissingPrices[0] != "input" || *view.Activities[0].ElapsedMillis != 2 {
		t.Fatal("nil merge aliases source")
	}
}

func TestAssistantInsightsMergeCostEvidenceStates(t *testing.T) {
	t.Parallel()
	known := &imgateway.AssistantInsights{ModelCalls: 1, Cost: &llmcost.Breakdown{Status: llmcost.StatusComplete, Available: true, Source: "catalog_inferred", TotalUSD: .1}}
	unknown := &imgateway.AssistantInsights{ModelCalls: 1, Cost: &llmcost.Breakdown{Status: llmcost.StatusUnknown, Source: "unknown", MissingPrices: []string{"input"}, Reason: "missing_prices"}}
	for _, test := range []struct {
		name     string
		previous *imgateway.AssistantInsights
		current  *imgateway.AssistantInsights
		status   string
	}{
		{"both complete", known, known, llmcost.StatusComplete},
		{"known then unknown", known, unknown, llmcost.StatusPartial},
		{"unknown then known", unknown, known, llmcost.StatusPartial},
		{"both unknown", unknown, unknown, llmcost.StatusUnknown},
		{"missing aggregate", known, &imgateway.AssistantInsights{ModelCalls: 1}, llmcost.StatusPartial},
		{"missing both", &imgateway.AssistantInsights{ModelCalls: 1}, &imgateway.AssistantInsights{}, llmcost.StatusUnknown},
		{"tool only phase", known, &imgateway.AssistantInsights{}, llmcost.StatusComplete},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := mergeAssistantInsights(test.previous, test.current)
			if got.Cost.Status != test.status || got.Cost.Available != (test.status == llmcost.StatusComplete) {
				t.Fatalf("cost evidence: %+v", got.Cost)
			}
			if len(got.Cost.MissingPrices) > 1 {
				t.Fatalf("duplicate missing price: %+v", got.Cost)
			}
		})
	}
}

func TestAssistantInsightsMergeActivityIDsRemainUniqueAndBounded(t *testing.T) {
	t.Parallel()
	previous, current := &imgateway.AssistantInsights{}, &imgateway.AssistantInsights{}
	for range 40 {
		previous.Activities = append(previous.Activities, imgateway.AssistantActivityView{ID: "duplicate", Name: "prepare"})
		current.Activities = append(current.Activities, imgateway.AssistantActivityView{ID: "duplicate", Name: "report"})
	}
	got := mergeAssistantInsights(previous, current)
	if len(got.Activities) != assistantActivityLimit || got.Activities[40].Name != "report" {
		t.Fatalf("bounded activities: %+v", got.Activities)
	}
	ids := make(map[string]bool)
	for _, activity := range got.Activities {
		if ids[activity.ID] {
			t.Fatal("duplicate phase activity ID")
		}
		ids[activity.ID] = true
	}
}
