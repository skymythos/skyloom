package llmcost

import (
	"encoding/json"
	"math"
	"testing"
)

func TestEstimatePreservesBucketBreakdown(t *testing.T) {
	got := Estimate(Usage{Input: 1_000_000, Output: 500_000, Reasoning: 250_000, CacheRead: 2_000_000, CacheWrite: 100_000}, Freeze("gateway@2/default", Prices{Input: 2, Output: 8, Reasoning: 8, CacheRead: .2, CacheWrite: 2.5}))
	if !got.Available || got.Source != "catalog_inferred" || got.ReleaseID != "gateway@2/default" {
		t.Fatalf("unexpected metadata: %+v", got)
	}
	if got.InputUSD != 2 || got.OutputUSD != 4 || got.ReasoningUSD != 2 || got.CacheReadUSD != .4 || got.CacheWriteUSD != .25 || got.TotalUSD != 8.65 {
		t.Fatalf("unexpected breakdown: %+v", got)
	}
}

func TestEstimateKeepsUnknownDifferentFromFree(t *testing.T) {
	got := Estimate(Usage{Input: 100}, Snapshot{})
	if got.Available || got.TotalUSD != 0 || got.Source != "unknown" {
		t.Fatalf("unconfigured pricing must remain unknown: %+v", got)
	}
}

func TestPricesRejectUnsafeValues(t *testing.T) {
	for _, prices := range []Prices{{Input: -1}, {Output: math.NaN()}, {CacheRead: math.Inf(1)}, {Reasoning: 1_000_001}} {
		if prices.Validate() == nil {
			t.Fatalf("expected invalid price: %+v", prices)
		}
	}
}

func TestNormalizeInclusiveUsage(t *testing.T) {
	got, err := Normalize(Usage{Input: 1000, Output: 500, Reasoning: 100, CacheRead: 800, InputIncludesCache: true, ReasoningIncludedInOutput: true})
	if err != nil || got.Input != 200 || got.Output != 400 || got.InputTotal != 1000 || got.OutputTotal != 500 || got.Total != 1500 {
		t.Fatalf("normalized usage: %+v, %v", got, err)
	}
	legacy, err := Normalize(Usage{Input: 200, Output: 400, Reasoning: 100, CacheRead: 800})
	if err != nil || legacy.InputTotal != 1000 || legacy.OutputTotal != 500 || legacy.Total != 1500 {
		t.Fatalf("legacy usage: %+v, %v", legacy, err)
	}
}

func TestEstimateInclusiveCacheAndReasoning(t *testing.T) {
	base := Usage{Input: 1000, Output: 500, Reasoning: 100, CacheRead: 800, InputIncludesCache: true, ReasoningIncludedInOutput: true}
	same := Estimate(base, Freeze("v1", Prices{Input: 10, CacheRead: 1, Output: 20}))
	if !same.Available || !same.HasAmount() || same.Status != StatusComplete || same.InputUSD != .002 || same.CacheReadUSD != .0008 || same.OutputUSD != .01 || same.ReasoningUSD != 0 || same.TotalUSD != .0128 {
		t.Fatalf("same output price: %+v", same)
	}
	separate := Estimate(base, Freeze("v1", Prices{Input: 10, CacheRead: 1, Output: 20, Reasoning: 30}))
	if !separate.Available || separate.OutputUSD != .008 || separate.ReasoningUSD != .003 || separate.TotalUSD != .0138 {
		t.Fatalf("separate reasoning price: %+v", separate)
	}
}

func TestEstimateMissingPricesAndZeroUsage(t *testing.T) {
	partial := Estimate(Usage{Input: 1000, Output: 500}, Freeze("v1", Prices{Input: 10}))
	if partial.Available || !partial.HasAmount() || partial.Status != StatusPartial || partial.TotalUSD != .01 || len(partial.MissingPrices) != 1 || partial.MissingPrices[0] != "output" {
		t.Fatalf("partial: %+v", partial)
	}
	noReasoningPrice := Estimate(Usage{Reasoning: 100}, Freeze("v1", Prices{Output: 20}))
	if noReasoningPrice.Status != StatusUnknown || noReasoningPrice.HasAmount() || len(noReasoningPrice.MissingPrices) != 1 || noReasoningPrice.MissingPrices[0] != "reasoning" {
		t.Fatalf("reasoning without price: %+v", noReasoningPrice)
	}
	for _, u := range []Usage{{}, {Input: 100}} {
		got := Estimate(u, Snapshot{})
		if got.Status != StatusUnknown || got.Available || got.HasAmount() || got.Reason == "" {
			t.Fatalf("unknown: %+v", got)
		}
	}
}

func TestBreakdownHasAmountSurvivesJSON(t *testing.T) {
	for _, input := range []Breakdown{
		Estimate(Usage{Input: 1000, Output: 500}, Freeze("v1", Prices{Input: 10})),
		{Available: true, Source: "provider_reported", TotalUSD: 0.01},
	} {
		encoded, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		var decoded Breakdown
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			t.Fatal(err)
		}
		if !decoded.HasAmount() || decoded.HasAmount() != input.HasAmount() {
			t.Fatalf("amount availability changed after JSON: %s", encoded)
		}
	}
	if (Breakdown{Status: StatusUnknown, TotalUSD: 0}).HasAmount() {
		t.Fatal("unknown amount became available")
	}
}

func TestEstimateRejectsSnapshotCurrencyAndUnit(t *testing.T) {
	for _, snapshot := range []Snapshot{
		{Currency: "EUR", Unit: USDPerMillion, Prices: Prices{Input: 10}},
		{Currency: "USD", Unit: "USD/token", Prices: Prices{Input: 10}},
	} {
		got := Estimate(Usage{Input: 1000}, snapshot)
		if got.Status != StatusUnknown || got.Available || got.HasAmount() || got.TotalUSD != 0 || got.Reason == "" {
			t.Fatalf("unsupported snapshot accepted: %+v", got)
		}
	}
	legacy := Estimate(Usage{Input: 1000}, Snapshot{Prices: Prices{Input: 10}})
	if !legacy.Available || legacy.TotalUSD != .01 {
		t.Fatalf("legacy empty currency/unit rejected: %+v", legacy)
	}
}

func TestNormalizeRejectsInvalidUsage(t *testing.T) {
	cases := []Usage{{Input: -1}, {Input: 100, CacheRead: 101, InputIncludesCache: true}, {Output: 99, Reasoning: 100, ReasoningIncludedInOutput: true}, {Input: math.MaxInt64, CacheRead: 1}, {Input: math.MaxInt64, Output: 1}, {CacheRead: math.MaxInt64, CacheWrite: 1}, {Output: math.MaxInt64, Reasoning: 1}}
	for _, u := range cases {
		if _, err := Normalize(u); err == nil {
			t.Fatalf("expected invalid usage: %+v", u)
		}
		got := Estimate(u, Freeze("v1", Prices{Input: 1}))
		if got.Status != StatusUnknown || got.Available || got.HasAmount() || got.Reason == "" {
			t.Fatalf("invalid result: %+v", got)
		}
	}
}

func TestPriceBucketsDecimalRoundingAndNamedBuckets(t *testing.T) {
	got := PriceBuckets([]TokenBucket{{"cacheWrite5m", 1, "0.0000005"}, {"cacheWrite1h", 1, "0.0000015"}, {"audio", 2, "1.25"}})
	if got.Status != StatusComplete || !got.HasAmount || got.Items[0].AmountUSD != .000000000001 || got.Items[1].AmountUSD != .000000000002 || got.Items[2].AmountUSD != .0000025 || got.TotalUSD != .000002500003 {
		t.Fatalf("rounded buckets: %+v", got)
	}
	missing := PriceBuckets([]TokenBucket{{"input", 1, "10"}, {"cacheWrite5m", 1, ""}})
	if missing.Status != StatusPartial || len(missing.MissingPrices) != 1 || missing.MissingPrices[0] != "cacheWrite5m" {
		t.Fatalf("missing price: %+v", missing)
	}
	for _, b := range [][]TokenBucket{{{"x", -1, "1"}}, {{"x", math.MaxInt64, "1"}, {"y", 1, "1"}}, {{"x", 1, "-1"}}, {{"x", 0, "-1"}}, {{"x", 1, "bad"}}, {{"x", 1, "1/2"}}, {{"x", 1, "1"}, {"x", 1, "1"}}} {
		invalid := PriceBuckets(b)
		if invalid.Status != StatusUnknown || invalid.Reason == "" || invalid.HasAmount {
			t.Fatalf("invalid buckets: %+v", invalid)
		}
	}
}

// 总输入超过阈值时整次调用按长上下文档计价，长上下文档中缺的单价沿用基础价；等于阈值时仍用基础价。
func TestEstimateUsesLongContextAboveThreshold(t *testing.T) {
	prices := Prices{Input: 4, Output: 20, Reasoning: 20, CacheRead: .4, LongContext: &LongContextPrices{ThresholdTokens: 272_000, Input: 8, Output: 30, CacheRead: .8}}
	long := Estimate(Usage{Input: 300_000, Output: 10_000}, Freeze("platform@1/gpt", prices))
	if !long.Available || !long.LongContext || long.InputUSD != 2.4 || long.OutputUSD != .3 || long.TotalUSD != 2.7 {
		t.Fatalf("long context: %+v", long)
	}
	// 缓存读取计入总输入：200000 + 100000 > 272000。推理价沿用基础价 20。
	cached := Estimate(Usage{Input: 200_000, CacheRead: 100_000, Output: 1_000, Reasoning: 1_000}, Freeze("", prices))
	if !cached.LongContext || cached.CacheReadUSD != .08 || cached.ReasoningUSD != .02 {
		t.Fatalf("cached long context: %+v", cached)
	}
	base := Estimate(Usage{Input: 272_000, Output: 10_000}, Freeze("", prices))
	if base.LongContext || base.InputUSD != 1.088 || base.OutputUSD != .2 {
		t.Fatalf("at threshold: %+v", base)
	}
}

func TestLongContextValidationAndJSON(t *testing.T) {
	for _, l := range []LongContextPrices{{Input: 1}, {ThresholdTokens: 10}, {ThresholdTokens: 10, Output: -1}} {
		if (Prices{Input: 1, LongContext: &l}).Validate() == nil {
			t.Fatalf("expected invalid long context: %+v", l)
		}
	}
	raw, err := json.Marshal(Prices{Input: 1, LongContext: &LongContextPrices{ThresholdTokens: 200_000, Input: 2}})
	if err != nil || string(raw) != `{"inputUsdPerMillion":1,"longContext":{"thresholdTokens":200000,"inputUsdPerMillion":2}}` {
		t.Fatalf("json: %s %v", raw, err)
	}
	if got, long := (Prices{Input: 1}).ForInput(1 << 40); long || got.Input != 1 {
		t.Fatalf("no long context: %+v", got)
	}
}
