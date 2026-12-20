package observability

import (
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
	"testing"
)

func TestCostSummaryPreservesPartialAmountsAcrossWorkNodes(t *testing.T) {
	var a, b CostSummary
	a.Add(llmcost.Estimate(llmcost.Usage{Input: 200, Output: 100}, llmcost.Freeze("test", llmcost.Prices{Input: 10})))
	b.Add(llmcost.Breakdown{Available: true, Status: "complete", Source: "provider_reported", Currency: "USD", TotalUSD: .003})
	a.merge(b)
	if a.Available || a.Status != "partial" || a.EstimatedUSD != .005 || a.Calls != 2 || a.UnknownCalls != 1 {
		t.Fatalf("summary=%+v", a)
	}
	a.Add(llmcost.Breakdown{Status: "unknown"})
	if a.Status != "partial" || a.EstimatedUSD != .005 || a.UnknownCalls != 2 {
		t.Fatalf("summary=%+v", a)
	}
}
