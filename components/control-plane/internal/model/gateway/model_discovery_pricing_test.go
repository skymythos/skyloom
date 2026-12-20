package llmgateway

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"

	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

func TestApiGoCatalogPricing(t *testing.T) {
	for _, tc := range []struct {
		name, fields string
		want         *llmcost.Prices
	}{
		{"headline", `"billing_unit":"1M","pricing_headline":{"input_usd_per_1m":0.25,"output_usd_per_1m":2.5,"reasoning_usd_per_1m":3.75,"cached_input_usd_per_1m":0.025,"cache_write_usd_per_1m":0.5}`, &llmcost.Prices{Input: 0.25, Output: 2.5, Reasoning: 3.75, CacheRead: 0.025, CacheWrite: 0.5}},
		{"items", `"billing_unit":"per_1m_tokens","price_items":[{"id":"input","price":0.25,"unit":"/1M"},{"id":"output","price":2.5,"unit":"/1M"},{"id":"thoughts","price":3.75,"unit":"/1M"},{"id":"cache_read","price":0.025,"unit":"/1M"},{"id":"cache_write","price":0.5,"unit":"/1M"}]`, &llmcost.Prices{Input: 0.25, Output: 2.5, Reasoning: 3.75, CacheRead: 0.025, CacheWrite: 0.5}},
		{"matching sources", `"billing_unit":"1M","pricing_headline":{"input_usd_per_1m":0.250000},"price_items":[{"id":"input","price":0.25,"unit":"/1M"}]`, &llmcost.Prices{Input: 0.25}},
		{"discount conflict stays unknown", `"billing_unit":"per_1m_tokens","pricing_headline":{"input_usd_per_1m":2,"effective_input_usd_per_1m":1},"price_items":[{"id":"input","price":1,"unit":"/1M"}]`, nil},
		{"cached input alias", `"billing_unit":"1M","price_items":[{"id":"cached_input","price":0.125,"unit":"/1M"}]`, &llmcost.Prices{CacheRead: 0.125}},
		{"conflicting cache aliases stay unknown", `"billing_unit":"1M","price_items":[{"id":"cache_read","price":1,"unit":"/1M"},{"id":"cached_input","price":2,"unit":"/1M"}]`, nil},
		{"cache write TTL stays unknown", `"billing_unit":"1M","pricing_headline":{"input_usd_per_1m":1,"cache_write_usd_per_1m":2,"cache_write_5m_usd_per_1m":3}`, &llmcost.Prices{Input: 1}},
		{"cache write item TTL stays unknown", `"billing_unit":"1M","price_items":[{"id":"input","price":1,"unit":"/1M"},{"id":"cache_write_5m","price":2,"unit":"/1M"},{"id":"cache_write_1h","price":3,"unit":"/1M"}]`, &llmcost.Prices{Input: 1}},
		{"headline tier", `"billing_unit":"1M","pricing_headline":{"input_usd_per_1m":1,"above_threshold":{"threshold_tokens":200000,"input_usd_per_1m":2}}`, &llmcost.Prices{Input: 1, LongContext: &llmcost.LongContextPrices{ThresholdTokens: 200000, Input: 2}}},
		{"tier reasoning follows output", `"billing_unit":"1M","pricing_headline":{"output_usd_per_1m":2,"reasoning_usd_per_1m":2,"above_threshold":{"threshold_tokens":10,"output_usd_per_1m":3}}`, &llmcost.Prices{Output: 2, Reasoning: 2, LongContext: &llmcost.LongContextPrices{ThresholdTokens: 10, Output: 3, Reasoning: 3}}},
		{"threshold only is no tier", `"billing_unit":"1M","pricing_headline":{"input_usd_per_1m":1,"above_threshold":{"threshold_tokens":200000}}`, &llmcost.Prices{Input: 1}},
		{"headline tier without threshold", `"billing_unit":"1M","pricing_headline":{"input_usd_per_1m":1,"above_threshold":{"input_usd_per_1m":2}}`, &llmcost.Prices{Input: 1}},
		{"item tier", `"billing_unit":"1M","price_items":[{"id":"input","price":1,"unit":"/1M"},{"id":"input_above_threshold","price":2,"unit":"/1M","condition":"input_tokens > 272000"},{"id":"image_above_threshold","price":9,"unit":"/1M","condition":"input_tokens > 1"}]`, &llmcost.Prices{Input: 1, LongContext: &llmcost.LongContextPrices{ThresholdTokens: 272000, Input: 2}}},
		{"mixed thresholds drop tier", `"billing_unit":"1M","price_items":[{"id":"input","price":1,"unit":"/1M"},{"id":"input_above_threshold","price":2,"unit":"/1M","condition":"input_tokens > 1000"},{"id":"output_above_threshold","price":3,"unit":"/1M","condition":"input_tokens > 2000"}]`, &llmcost.Prices{Input: 1}},
		{"unknown condition drops tier", `"billing_unit":"1M","price_items":[{"id":"input","price":1,"unit":"/1M"},{"id":"input_above_threshold","price":2,"unit":"/1M","condition":"output_tokens > 1000"}]`, &llmcost.Prices{Input: 1}},
		{"condition only", `"billing_unit":"1M","price_items":[{"id":"input","price":1,"unit":"/1M","condition":"input_tokens > 200000"}]`, nil},
		{"time range keeps base", `"billing_unit":"1M","pricing_headline":{"input_usd_per_1m":1,"output_usd_per_1m":4},"time_range_prices":[{"pricing_headline":{"input_usd_per_1m":2,"output_usd_per_1m":3}}]`, &llmcost.Prices{Input: 1, Output: 4}},
		{"time range keeps explicit tier", `"billing_unit":"1M","pricing_headline":{"input_usd_per_1m":1,"above_threshold":{"threshold_tokens":10,"input_usd_per_1m":2}},"time_range_prices":[{"pricing_headline":{"input_usd_per_1m":1,"above_threshold":{"threshold_tokens":10,"input_usd_per_1m":3}}}]`, &llmcost.Prices{Input: 1, LongContext: &llmcost.LongContextPrices{ThresholdTokens: 10, Input: 2}}},
		{"time range does not override tier", `"billing_unit":"1M","pricing_headline":{"input_usd_per_1m":1,"above_threshold":{"threshold_tokens":10,"input_usd_per_1m":2}},"time_range_prices":[{"pricing_headline":{"input_usd_per_1m":1,"above_threshold":{"threshold_tokens":20,"input_usd_per_1m":3}}}]`, &llmcost.Prices{Input: 1, LongContext: &llmcost.LongContextPrices{ThresholdTokens: 10, Input: 2}}},
		{"time range is ignored", `"billing_unit":"1M","pricing_headline":{"input_usd_per_1m":1},"time_range_prices":[{"pricing_headline":false}]`, &llmcost.Prices{Input: 1}},
		{"missing unit", `"pricing_headline":{"input_usd_per_1m":1}`, nil},
		{"per call", `"billing_unit":"request","pricing_headline":{"input_usd_per_1m":1}`, nil},
		{"wrong item unit", `"billing_unit":"1M","price_items":[{"id":"input","price":1,"unit":"/1K"}]`, nil},
		{"conflicting sources", `"billing_unit":"1M","pricing_headline":{"input_usd_per_1m":1},"price_items":[{"id":"input","price":2,"unit":"/1M"}]`, nil},
		{"conflicting duplicate items", `"billing_unit":"1M","price_items":[{"id":"input","price":1,"unit":"/1M"},{"id":"input","price":2,"unit":"/1M"}]`, nil},
		{"zero remains unknown", `"billing_unit":"1M","pricing_headline":{"input_usd_per_1m":0}`, nil},
		{"malformed headline", `"billing_unit":"1M","pricing_headline":false`, nil},
		{"malformed items", `"billing_unit":"1M","price_items":{}`, nil},
		{"invalid time range is ignored", `"billing_unit":"1M","pricing_headline":{"input_usd_per_1m":1},"time_range_prices":{}`, &llmcost.Prices{Input: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := `{"data":[{"id":"model-a",` + tc.fields + `}]}`
			got, err := decodeModelCatalog(strings.NewReader(payload), "https://api.apigo.ai/v1/models")
			if err != nil || len(got) != 1 || !reflect.DeepEqual(got[0].Pricing, tc.want) {
				t.Fatalf("catalog = %#v, %v; want prices %#v", got, err, tc.want)
			}
			generic, err := decodeModelCatalog(strings.NewReader(payload), "https://other.example/v1/models")
			if err != nil || len(generic) != 1 || generic[0].Pricing != nil {
				t.Fatal("APIGo pricing was inferred on a generic endpoint")
			}
		})
	}
}

// testdata 是 2026-10-10 api.apigo.ai /v1/models 的真实响应节选，只保留价格字段。
func TestApiGoCatalogPricingFixture(t *testing.T) {
	payload, err := os.ReadFile(filepath.Join("testdata", "apigo-models-2026-10-10.json"))
	if err != nil {
		t.Fatal(err)
	}
	models, err := decodeModelCatalog(bytes.NewReader(payload), "https://api.apigo.ai/v1/models")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]*llmcost.Prices{}
	for _, model := range models {
		got[model.ModelID] = model.Pricing
	}
	want := map[string]*llmcost.Prices{
		// 没有 billing_unit 的路由模型不导入价格。
		"apigo/lyra-auto": nil,
		// 缓存写入同时有多个 TTL，基础缓存写入价保持未知；长上下文阶梯来自明细。
		"claude-haiku-5-5": {Input: 0.1, Output: 0.5, CacheRead: 0.01,
			LongContext: &llmcost.LongContextPrices{ThresholdTokens: 100000, Input: 0.5, Output: 2.5, CacheRead: 0.05, CacheWrite: 0.625}},
		// above_threshold 只有阈值，没有阶梯；缓存写入只有 5m/1h 价。
		"claude-opus-4-6": {Input: 5, Output: 25, Reasoning: 25, CacheRead: 0.5},
		// 使用基础价，忽略分时价格。
		"deepseek-v4-flash-0731": {Input: 0.44, Output: 1.32, CacheRead: 0.014},
		"gemini-3.1-pro-preview": {Input: 2, Output: 12, Reasoning: 12, CacheRead: 0.2,
			LongContext: &llmcost.LongContextPrices{ThresholdTokens: 200000, Input: 4, Output: 18, Reasoning: 18, CacheRead: 0.4}},
		"gpt-5.6-sol": {Input: 4, Output: 20, Reasoning: 20, CacheRead: 0.4, CacheWrite: 5,
			LongContext: &llmcost.LongContextPrices{ThresholdTokens: 272000, Input: 8, Output: 30, Reasoning: 30, CacheRead: 0.8, CacheWrite: 10}},
		// cache_read 与 cached_input 价格不同，基础缓存读取价保持未知。
		"gpt-6-luna": {Input: 0.1, Output: 0.5, Reasoning: 0.5, CacheWrite: 0.125,
			LongContext: &llmcost.LongContextPrices{ThresholdTokens: 272000, Input: 0.2, Output: 0.75, Reasoning: 0.75, CacheRead: 0.02, CacheWrite: 0.25}},
		"kimi-k3": {Input: 3, Output: 15, CacheRead: 0.3},
	}
	if !reflect.DeepEqual(got, want) {
		for id := range want {
			if !reflect.DeepEqual(got[id], want[id]) {
				t.Errorf("%s = %#v; want %#v", id, got[id], want[id])
			}
		}
		t.Fatalf("models = %d; want %d", len(got), len(want))
	}
}

func TestApiGoCatalogInvalidPricePreservesOtherBuckets(t *testing.T) {
	for _, value := range []string{`null`, `-1`, `1000001`, `1e999`, `"1"`, `true`, `{}`} {
		payload := `{"data":[{"id":"model-a","billing_unit":"1M","pricing_headline":{"input_usd_per_1m":` + value + `,"output_usd_per_1m":2}}]}`
		got, err := decodeModelCatalog(strings.NewReader(payload), "https://api.apigo.ai/v1/models")
		if err != nil || len(got) != 1 || !reflect.DeepEqual(got[0].Pricing, &llmcost.Prices{Output: 2}) {
			t.Fatalf("invalid price %s affected usable metadata: %#v, %v", value, got, err)
		}
	}
}

func TestDiscoveredPricesPersistAndEstimateFrozenCost(t *testing.T) {
	models, err := decodeModelCatalog(strings.NewReader(`{"data":[{"id":"model-a","billing_unit":"1M","pricing_headline":{"input_usd_per_1m":1,"output_usd_per_1m":2,"reasoning_usd_per_1m":3,"cached_input_usd_per_1m":4,"cache_write_usd_per_1m":5}}]}`), "https://api.apigo.ai/v1/models")
	if err != nil || len(models) != 1 || models[0].Pricing == nil {
		t.Fatal("prices were not discovered")
	}
	config := Config{Path: filepath.Join(t.TempDir(), "gateway.json"), EncryptionKey: testKey()}
	registry, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	admin := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}})
	gateway := testGateway()
	model := gateway.Models["coding"]
	model.Pricing = *models[0].Pricing
	gateway.Models["coding"] = model
	saved, err := registry.Save(admin, SaveRequest{Gateway: gateway})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SetPlatform(admin, SetPlatformCredentialRequest{GatewayID: saved.ID, APIKey: "fixture-secret"}); err != nil {
		t.Fatal(err)
	}
	registry, err = New(config)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := registry.ResolvePlatformModel(t.Context(), ModelRef{GatewayID: saved.ID, Model: "coding"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	usage := llmcost.Usage{Input: 1000000, Output: 1000000, Reasoning: 1000000, CacheRead: 1000000, CacheWrite: 1000000}
	cost := llmcost.Estimate(usage, resolved.Pricing)
	if !cost.Available || cost.Source != "catalog_inferred" || cost.TotalUSD != 15 || cost.ReleaseID != "openai-prod@1/coding" {
		t.Fatalf("cost = %+v", cost)
	}
	model.Pricing.Input = 10
	saved.Models["coding"] = model
	if _, err = registry.Save(admin, SaveRequest{Gateway: saved, ExpectedRevision: saved.Revision}); err != nil {
		t.Fatal(err)
	}
	if llmcost.Estimate(usage, resolved.Pricing).TotalUSD != 15 {
		t.Fatal("historical pricing snapshot changed")
	}
}
