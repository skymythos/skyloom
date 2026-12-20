package llmgateway

import (
	"bytes"
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"

	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

type apiGoPriceItem struct {
	ID        string          `json:"id"`
	Price     json.RawMessage `json:"price"`
	Unit      string          `json:"unit"`
	Condition string          `json:"condition"`
}

// apiGoRates 依次保存输入、输出、推理、缓存读取和缓存写入的百万 token 单价；0 表示未知。
type apiGoRates [5]float64

// apiGoTier 是长上下文阶梯。threshold 为 0 表示没有阶梯，为 -1 表示阶梯无法确定。
type apiGoTier struct {
	threshold int64
	rates     apiGoRates
}

type apiGoBucket struct {
	headline []string
	items    []string
}

var apiGoBuckets = [len(apiGoRates{})]apiGoBucket{
	{headline: []string{"input_usd_per_1m"}, items: []string{"input"}},
	{headline: []string{"output_usd_per_1m"}, items: []string{"output"}},
	{headline: []string{"reasoning_usd_per_1m"}, items: []string{"thoughts"}},
	{headline: []string{"cached_input_usd_per_1m"}, items: []string{"cache_read", "cached_input"}},
	{
		headline: []string{"cache_write_usd_per_1m"},
		items:    []string{"cache_write"},
	},
}

const (
	apiGoTierSuffix    = "_above_threshold"
	apiGoTierCondition = "input_tokens >"
)

// APIGo 的目录金额为 USD，billing_unit 为 per_1m_tokens（旧版 1M）时对应 Fusion 的百万 token 单价。
// 只导入基础价和明确的长上下文阶梯；忽略分时折扣，冲突或多 TTL 的计费桶保持未知。
func apiGoPricing(unitRaw, headlineRaw, itemsRaw json.RawMessage) *llmcost.Prices {
	var unit string
	if json.Unmarshal(unitRaw, &unit) != nil || unit != "per_1m_tokens" && unit != "1M" {
		return nil
	}
	base, tier, ok := apiGoPriceSet(headlineRaw, itemsRaw)
	if !ok {
		return nil
	}
	prices := base.prices()
	if tier.threshold > 0 {
		prices.LongContext = apiGoLongContext(prices, tier)
	}
	if !prices.Available() || prices.Validate() != nil {
		return nil
	}
	return &prices
}

// APIGo 的阶梯不列推理价。推理按输出计费，所以长上下文推理价取基础推理价与阶梯输出价中的高者。
func apiGoLongContext(base llmcost.Prices, tier apiGoTier) *llmcost.LongContextPrices {
	long := tier.rates.prices()
	if long.Reasoning == 0 && base.Reasoning > 0 {
		long.Reasoning = math.Max(base.Reasoning, long.Output)
	}
	return &llmcost.LongContextPrices{
		ThresholdTokens: tier.threshold,
		Input:           long.Input,
		Output:          long.Output,
		Reasoning:       long.Reasoning,
		CacheRead:       long.CacheRead,
		CacheWrite:      long.CacheWrite,
	}
}

// apiGoPriceSet 解析基础价格，核对目录明细与基础 headline。
func apiGoPriceSet(headlineRaw, itemsRaw json.RawMessage) (apiGoRates, apiGoTier, bool) {
	var headline map[string]json.RawMessage
	if hasCatalogValue(headlineRaw) && json.Unmarshal(headlineRaw, &headline) != nil {
		return apiGoRates{}, apiGoTier{}, false
	}
	var items []apiGoPriceItem
	if hasCatalogValue(itemsRaw) && json.Unmarshal(itemsRaw, &items) != nil {
		return apiGoRates{}, apiGoTier{}, false
	}
	if len(items) == 0 {
		rates := apiGoHeadlineRates(headline)
		if apiGoHasCacheTTL(headline, items) {
			rates[4] = 0
		}
		return rates, apiGoHeadlineTier(headline), true
	}
	base := apiGoItemRates(items, false)
	if apiGoHasCacheTTL(headline, items) {
		base[4] = 0
	}
	if !apiGoHeadlineAgrees(headline, base) {
		return apiGoRates{}, apiGoTier{}, false
	}
	return base, apiGoCatalogTier(headline, items), true
}

// 两个来源都声明阶梯时必须一致；只有一个来源声明时使用该来源。
func apiGoCatalogTier(headline map[string]json.RawMessage, items []apiGoPriceItem) apiGoTier {
	a := apiGoHeadlineTier(headline)
	b := newAPIGoTier(apiGoItemThreshold(items), apiGoItemRates(items, true))
	if a.threshold == 0 {
		return b
	}
	if b.threshold == 0 {
		return a
	}
	if a.threshold != b.threshold || a.threshold < 0 {
		return apiGoTier{threshold: -1}
	}
	for i, rate := range a.rates {
		if b.rates[i] > 0 && rate > 0 && b.rates[i] != rate {
			return apiGoTier{threshold: -1}
		}
		if b.rates[i] == 0 {
			b.rates[i] = rate
		}
	}
	return b
}

func apiGoHeadlineRates(headline map[string]json.RawMessage) apiGoRates {
	var rates apiGoRates
	for i, bucket := range apiGoBuckets {
		var values []float64
		valid := true
		for _, key := range bucket.headline {
			if !hasCatalogValue(headline[key]) {
				continue
			}
			price, ok := apiGoPrice(headline[key])
			valid = valid && ok
			values = append(values, price)
		}
		if valid {
			rates[i] = apiGoPick(values)
		}
	}
	return rates
}

// 只有阈值、没有价格的 above_threshold 表示没有阶梯。
func apiGoHeadlineTier(headline map[string]json.RawMessage) apiGoTier {
	var above map[string]json.RawMessage
	if !hasCatalogValue(headline["above_threshold"]) || json.Unmarshal(headline["above_threshold"], &above) != nil {
		return apiGoTier{}
	}
	var threshold int64
	if json.Unmarshal(above["threshold_tokens"], &threshold) != nil || threshold <= 0 {
		threshold = -1
	}
	return newAPIGoTier(threshold, apiGoHeadlineRates(above))
}

// apiGoItemRates 读取普通明细，或在 conditional 为 true 时读取长上下文明细。
func apiGoItemRates(items []apiGoPriceItem, conditional bool) apiGoRates {
	var values [len(apiGoRates{})][]float64
	var invalid [len(apiGoRates{})]bool
	seen := make(map[string]bool)
	for _, item := range items {
		if (item.Condition != "") != conditional {
			continue
		}
		i := apiGoItemBucket(item, conditional)
		if i < 0 {
			continue
		}
		price, ok := apiGoPrice(item.Price)
		invalid[i] = invalid[i] || !ok || item.Unit != "/1M" || seen[item.ID]
		seen[item.ID] = true
		values[i] = append(values[i], price)
	}
	var rates apiGoRates
	for i := range apiGoBuckets {
		if !invalid[i] {
			rates[i] = apiGoPick(values[i])
		}
	}
	return rates
}

func apiGoItemBucket(item apiGoPriceItem, conditional bool) int {
	id := item.ID
	if conditional {
		id = strings.TrimSuffix(id, apiGoTierSuffix)
	}
	for i, bucket := range apiGoBuckets {
		if slices.Contains(bucket.items, id) {
			return i
		}
	}
	return -1
}

// 长上下文明细必须使用同一个 "input_tokens > N" 条件，否则阶梯无法确定。
func apiGoItemThreshold(items []apiGoPriceItem) int64 {
	var threshold int64
	for _, item := range items {
		if item.Condition == "" || apiGoItemBucket(item, true) < 0 {
			continue
		}
		rest, found := strings.CutPrefix(item.Condition, apiGoTierCondition)
		value, err := strconv.ParseInt(strings.TrimSpace(rest), 10, 64)
		if !found || err != nil || value <= 0 || threshold != 0 && value != threshold {
			return -1
		}
		threshold = value
	}
	return threshold
}

// 基础 headline 与普通明细必须一致，不用 effective_* 或分时折扣替代基础价。
func apiGoHeadlineAgrees(headline map[string]json.RawMessage, base apiGoRates) bool {
	for i, name := range []string{"input", "output"} {
		raw := headline[name+"_usd_per_1m"]
		if price, ok := apiGoPrice(raw); ok && base[i] > 0 && price != base[i] {
			return false
		}
	}
	return true
}

func apiGoPick(values []float64) float64 {
	var result float64
	for i, value := range values {
		if i > 0 && value != result {
			return 0
		}
		result = math.Max(result, value)
	}
	return result
}

func newAPIGoTier(threshold int64, rates apiGoRates) apiGoTier {
	if rates == (apiGoRates{}) {
		return apiGoTier{}
	}
	return apiGoTier{threshold: threshold, rates: rates}
}

func (r apiGoRates) prices() llmcost.Prices {
	return llmcost.Prices{Input: r[0], Output: r[1], Reasoning: r[2], CacheRead: r[3], CacheWrite: r[4]}
}

func apiGoPrice(raw json.RawMessage) (float64, bool) {
	var value float64
	if !hasCatalogValue(raw) || json.Unmarshal(raw, &value) != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 1_000_000 {
		return 0, false
	}
	return value, true
}

func hasCatalogValue(raw json.RawMessage) bool {
	value := bytes.TrimSpace(raw)
	return len(value) > 0 && !bytes.Equal(value, []byte("null"))
}

func apiGoHasCacheTTL(headline map[string]json.RawMessage, items []apiGoPriceItem) bool {
	if hasCatalogValue(headline["cache_write_5m_usd_per_1m"]) || hasCatalogValue(headline["cache_write_1h_usd_per_1m"]) {
		return true
	}
	for _, item := range items {
		if item.ID == "cache_write_5m" || item.ID == "cache_write_1h" {
			return true
		}
	}
	return false
}
