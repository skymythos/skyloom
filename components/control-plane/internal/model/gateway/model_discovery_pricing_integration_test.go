package llmgateway

import (
	"reflect"
	"strings"
	"testing"

	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

func TestApiGoIntegratedCatalogRules(t *testing.T) {
	for _, tc := range []struct {
		name, fields string
		want         *llmcost.Prices
	}{
		{"matching aliases", `"price_items":[{"id":"cache_read","price":1,"unit":"/1M"},{"id":"cached_input","price":1,"unit":"/1M"}]`, &llmcost.Prices{CacheRead: 1}},
		{"duplicate ID", `"price_items":[{"id":"input","price":1,"unit":"/1M"},{"id":"input","price":1,"unit":"/1M"}]`, nil},
		{"cache conflict preserves input", `"price_items":[{"id":"input","price":1,"unit":"/1M"},{"id":"cache_read","price":1,"unit":"/1M"},{"id":"cached_input","price":2,"unit":"/1M"}]`, &llmcost.Prices{Input: 1}},
		{"schedule cannot supply base", `"time_range_prices":[{"pricing_headline":{"input_usd_per_1m":2}}]`, nil},
		{"headline tier with base items", `"pricing_headline":{"above_threshold":{"threshold_tokens":10,"input_usd_per_1m":2}},"price_items":[{"id":"input","price":1,"unit":"/1M"}]`, &llmcost.Prices{Input: 1, LongContext: &llmcost.LongContextPrices{ThresholdTokens: 10, Input: 2}}},
		{"tier threshold conflict", `"pricing_headline":{"above_threshold":{"threshold_tokens":20,"input_usd_per_1m":2}},"price_items":[{"id":"input","price":1,"unit":"/1M"},{"id":"input_above_threshold","price":2,"unit":"/1M","condition":"input_tokens > 10"}]`, &llmcost.Prices{Input: 1}},
		{"tier rate conflict", `"pricing_headline":{"above_threshold":{"threshold_tokens":10,"input_usd_per_1m":3}},"price_items":[{"id":"input","price":1,"unit":"/1M"},{"id":"input_above_threshold","price":2,"unit":"/1M","condition":"input_tokens > 10"}]`, &llmcost.Prices{Input: 1}},
		{"matching tiers", `"pricing_headline":{"above_threshold":{"threshold_tokens":10,"input_usd_per_1m":2,"output_usd_per_1m":3}},"price_items":[{"id":"input","price":1,"unit":"/1M"},{"id":"input_above_threshold","price":2,"unit":"/1M","condition":"input_tokens > 10"}]`, &llmcost.Prices{Input: 1, LongContext: &llmcost.LongContextPrices{ThresholdTokens: 10, Input: 2, Output: 3}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := `{"data":[{"id":"model","billing_unit":"per_1m_tokens",` + tc.fields + `}]}`
			models, err := decodeModelCatalog(strings.NewReader(payload), "https://api.apigo.ai/v1/models")
			if err != nil || len(models) != 1 || !reflect.DeepEqual(models[0].Pricing, tc.want) {
				t.Fatalf("models = %+v, %v; want %+v", models, err, tc.want)
			}
		})
	}
}
