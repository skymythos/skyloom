package agentconversation

import (
	"encoding/json"
	"reflect"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	observationcontract "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

func TestObservationFactsUseFrozenPricesWhenProviderDoesNotReportCost(t *testing.T) {
	t.Parallel()
	full := llmcost.Prices{Input: 0.3, Output: 1.2, CacheRead: 0.03}
	partial := llmcost.Prices{Input: 0.3, Output: 1.2}
	reported, free := 0.01, 0.0
	for _, tc := range []struct {
		name     string
		prices   llmcost.Prices
		reported *float64
		micros   int64
		known    bool
	}{
		{"catalog", full, nil, 924, true},
		{"reported", full, &reported, 10000, true},
		{"reported_zero", full, &free, 0, true},
		{"missing_cache_price", partial, nil, 900, false},
		{"unpriced", llmcost.Prices{}, nil, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := openTest(t)
			request := fixture("pricing-" + tc.name)
			pricing := llmcost.Snapshot{ReleaseID: "frozen@1/deepseek", Currency: "USD", Unit: "USD/1M tokens", Prices: tc.prices}
			request.Turn.Model, _ = json.Marshal(struct {
				ModelID string           `json:"modelId"`
				Pricing llmcost.Snapshot `json:"pricing"`
			}{"deepseek", pricing})
			accepted, _, err := store.Accept(t.Context(), request, tc.name)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.Start(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID); err != nil {
				t.Fatal(err)
			}
			appendObserved(t, store, accepted, native.Event{Sequence: 1, Kind: "usage", UsageScope: "model_call", InputTokens: 1000, OutputTokens: 500, ReasoningTokens: 100, ReasoningIncludedInOutput: true, CacheReadTokens: 800, ReportedCostUSD: tc.reported})
			appendObserved(t, store, accepted, native.Event{Sequence: 2, Kind: "usage", UsageScope: "turn", InputTokens: 1000, OutputTokens: 500, CacheReadTokens: 800})
			appendObserved(t, store, accepted, native.Event{Sequence: 3, Kind: "completed"})
			value := observation(t, store, accepted.Turn.ID)
			var calls []observationcontract.Fact
			for _, fact := range value.Facts {
				if fact.Kind == "usage" || fact.Kind == "fallback_usage" {
					calls = append(calls, fact)
				}
			}
			if len(calls) != 1 || calls[0].CostMicros != tc.micros || calls[0].CostKnown != tc.known {
				t.Fatalf("frozen cost lost, duplicated or mispriced: %+v", calls)
			}
			if tc.reported == nil && tc.prices.Available() && calls[0].PriceReleaseID != pricing.ReleaseID {
				t.Fatalf("missing frozen price attribution: %+v", calls[0])
			}
			if replay := observation(t, store, accepted.Turn.ID); !reflect.DeepEqual(value.Facts, replay.Facts) {
				t.Fatal("repeated export changed fact identities or frozen cost")
			}
		})
	}
}
