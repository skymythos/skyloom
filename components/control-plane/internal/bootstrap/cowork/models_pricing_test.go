package cowork

import (
	"encoding/json"
	"testing"

	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

// 网关单价转换为合约单价时保留长上下文档，两边的 JSON 相同，所以 Worker 能按同一结构解码。
func TestPricingRatesKeepLongContext(t *testing.T) {
	t.Parallel()
	for _, prices := range []llmcost.Prices{
		{Input: 4, Output: 20},
		{Input: 4, Output: 20, CacheRead: .4, LongContext: &llmcost.LongContextPrices{ThresholdTokens: 272000, Input: 8, Output: 30, Reasoning: 1, CacheRead: .8, CacheWrite: 10}},
	} {
		want, _ := json.Marshal(prices)
		got, _ := json.Marshal(pricingRates(prices))
		if string(got) != string(want) {
			t.Fatalf("pricing rates = %s, want %s", got, want)
		}
	}
}
