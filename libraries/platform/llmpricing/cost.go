// Package llmcost 归一化模型用量并估算目录价格；结果不是供应商账单。
package llmcost

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
)

const USDPerMillion = "USD/1M tokens"
const (
	StatusComplete = "complete"
	StatusPartial  = "partial"
	StatusUnknown  = "unknown"
)

var (
	ErrInvalidPrice = errors.New("invalid LLM token price")
	ErrInvalidUsage = errors.New("invalid LLM token usage")
)

// Prices 保存每百万 Token 的美元单价；零值表示未配置，不表示免费。
// LongContext 是可选的长上下文档，见 LongContextPrices。
type Prices struct {
	Input       float64            `json:"inputUsdPerMillion,omitempty"`
	Output      float64            `json:"outputUsdPerMillion,omitempty"`
	Reasoning   float64            `json:"reasoningUsdPerMillion,omitempty"`
	CacheRead   float64            `json:"cacheReadUsdPerMillion,omitempty"`
	CacheWrite  float64            `json:"cacheWriteUsdPerMillion,omitempty"`
	LongContext *LongContextPrices `json:"longContext,omitempty"`
}

// LongContextPrices 是长上下文档：一次调用的总输入（含缓存读写）超过 ThresholdTokens 时，
// 整次调用改用这一档的单价。这一档中为零的单价沿用基础价。
type LongContextPrices struct {
	ThresholdTokens int64   `json:"thresholdTokens"`
	Input           float64 `json:"inputUsdPerMillion,omitempty"`
	Output          float64 `json:"outputUsdPerMillion,omitempty"`
	Reasoning       float64 `json:"reasoningUsdPerMillion,omitempty"`
	CacheRead       float64 `json:"cacheReadUsdPerMillion,omitempty"`
	CacheWrite      float64 `json:"cacheWriteUsdPerMillion,omitempty"`
}

// Available 报告目录是否配置至少一个正单价，不代表某次用量已完整计价。
func (p Prices) Available() bool {
	return p.Input > 0 || p.Output > 0 || p.Reasoning > 0 || p.CacheRead > 0 || p.CacheWrite > 0
}

// Validate 拒绝负数、非有限数和超出原有价格上限的单价。长上下文档还要求阈值为正、
// 至少有一个正单价。
func (p Prices) Validate() error {
	if err := validRates(p.Input, p.Output, p.Reasoning, p.CacheRead, p.CacheWrite); err != nil {
		return err
	}
	if l := p.LongContext; l != nil {
		if l.ThresholdTokens <= 0 || !(l.Input > 0 || l.Output > 0 || l.Reasoning > 0 || l.CacheRead > 0 || l.CacheWrite > 0) {
			return ErrInvalidPrice
		}
		return validRates(l.Input, l.Output, l.Reasoning, l.CacheRead, l.CacheWrite)
	}
	return nil
}

func validRates(values ...float64) error {
	for _, v := range values {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1_000_000 {
			return ErrInvalidPrice
		}
	}
	return nil
}

// ForInput 返回总输入为 inputTotal 的一次调用使用的单价，结果不含长上下文档。
// 第二个返回值报告是否使用了长上下文档。
// 例如阈值 272000、长上下文输入价 8：inputTotal=300000 时 Input=8，其余为零的项沿用基础价。
func (p Prices) ForInput(inputTotal int64) (Prices, bool) {
	l := p.LongContext
	p.LongContext = nil
	if l == nil || inputTotal <= l.ThresholdTokens {
		return p, false
	}
	pick := func(tier, base float64) float64 {
		if tier > 0 {
			return tier
		}
		return base
	}
	return Prices{Input: pick(l.Input, p.Input), Output: pick(l.Output, p.Output), Reasoning: pick(l.Reasoning, p.Reasoning), CacheRead: pick(l.CacheRead, p.CacheRead), CacheWrite: pick(l.CacheWrite, p.CacheWrite)}, true
}

// Snapshot 固化 Run 或会话使用的价格及目录版本。长上下文档由 Estimate 按每次调用的输入选择；
// 时段等其他规则须在冻结前解析。
type Snapshot struct {
	ReleaseID string `json:"releaseId,omitempty"`
	Currency  string `json:"currency,omitempty"`
	Unit      string `json:"unit,omitempty"`
	Prices    Prices `json:"prices"`
}

// Freeze 将价格固定为美元每百万 Token 的目录快照，不执行价格规则解析。
func Freeze(releaseID string, prices Prices) Snapshot {
	return Snapshot{ReleaseID: releaseID, Currency: "USD", Unit: USDPerMillion, Prices: prices}
}

// Usage 保存原始五类 Token 用量。两个包含标志默认为 false，兼容历史互斥桶；
// 若 Input 已包含缓存或 Output 已包含推理，调用方须显式设为 true。
type Usage struct {
	Input, Output, Reasoning, CacheRead, CacheWrite int64
	InputIncludesCache, ReasoningIncludedInOutput   bool
}

// NormalizedUsage 保存展示总量与互斥计价桶。InputTotal 包含缓存，
// OutputTotal 包含推理，Total 为两者之和；Input/Output 不含其细分桶。
type NormalizedUsage struct {
	InputTotal, OutputTotal, Total                  int64
	Input, Output, Reasoning, CacheRead, CacheWrite int64
}

// Normalize 校验非负数、包含关系与 int64 加法边界，并形成互斥桶。
// Input=1000、CacheRead=800、InputIncludesCache=true → Input=200、InputTotal=1000；
// 若 CacheRead=1001 → ErrInvalidUsage。该函数不修改输入或外部状态。
func Normalize(u Usage) (NormalizedUsage, error) {
	for _, v := range []int64{u.Input, u.Output, u.Reasoning, u.CacheRead, u.CacheWrite} {
		if v < 0 {
			return NormalizedUsage{}, fmt.Errorf("%w: negative token count", ErrInvalidUsage)
		}
	}
	cache, ok := addCounts(u.CacheRead, u.CacheWrite)
	if !ok {
		return NormalizedUsage{}, fmt.Errorf("%w: cache token total overflows int64", ErrInvalidUsage)
	}
	n := NormalizedUsage{Reasoning: u.Reasoning, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite}
	if u.InputIncludesCache {
		if cache > u.Input {
			return NormalizedUsage{}, fmt.Errorf("%w: cache tokens exceed included input", ErrInvalidUsage)
		}
		n.InputTotal, n.Input = u.Input, u.Input-cache
	} else {
		n.Input = u.Input
		n.InputTotal, ok = addCounts(u.Input, cache)
		if !ok {
			return NormalizedUsage{}, fmt.Errorf("%w: input token total overflows int64", ErrInvalidUsage)
		}
	}
	if u.ReasoningIncludedInOutput {
		if u.Reasoning > u.Output {
			return NormalizedUsage{}, fmt.Errorf("%w: reasoning tokens exceed included output", ErrInvalidUsage)
		}
		n.OutputTotal, n.Output = u.Output, u.Output-u.Reasoning
	} else {
		n.Output = u.Output
		n.OutputTotal, ok = addCounts(u.Output, u.Reasoning)
		if !ok {
			return NormalizedUsage{}, fmt.Errorf("%w: output token total overflows int64", ErrInvalidUsage)
		}
	}
	n.Total, ok = addCounts(n.InputTotal, n.OutputTotal)
	if !ok {
		return NormalizedUsage{}, fmt.Errorf("%w: total token count overflows int64", ErrInvalidUsage)
	}
	return n, nil
}
func addCounts(a, b int64) (int64, bool) {
	if a > math.MaxInt64-b {
		return 0, false
	}
	return a + b, true
}

// Breakdown 保存五类费用。Available 仅在 Status=complete 时为 true；
// partial 保留已知 TotalUSD，MissingPrices 指出未定价的正用量桶。
type Breakdown struct {
	Available     bool     `json:"available"`
	Status        string   `json:"status"`
	Reason        string   `json:"reason,omitempty"`
	MissingPrices []string `json:"missingPrices,omitempty"`
	Source        string   `json:"source"`
	// LongContext 报告这次调用是否按长上下文档计价。
	LongContext   bool    `json:"longContext,omitempty"`
	Currency      string  `json:"currency,omitempty"`
	ReleaseID     string  `json:"releaseId,omitempty"`
	InputUSD      float64 `json:"inputUsd,omitempty"`
	OutputUSD     float64 `json:"outputUsd,omitempty"`
	ReasoningUSD  float64 `json:"reasoningUsd,omitempty"`
	CacheReadUSD  float64 `json:"cacheReadUsd,omitempty"`
	CacheWriteUSD float64 `json:"cacheWriteUsd,omitempty"`
	TotalUSD      float64 `json:"totalUsd,omitempty"`
}

// HasAmount 报告已知金额是否可汇总；partial 包含已计价部分，历史和供应商金额可用
// Available 表达。只依据序列化字段判断，JSON 往返后结果保持一致。
func (b Breakdown) HasAmount() bool {
	return b.Status == StatusComplete || b.Status == StatusPartial || b.Available
}

// TokenBucket 表示一个互斥计价桶。USDPerMillion 接受十进制字符串；
// 空串或 "0" 表示未配置。调用方负责先按协议消除桶间重叠。
type TokenBucket struct {
	Name          string
	Tokens        int64
	USDPerMillion string
}

// PricedBucket 保存一个互斥桶的计价结果；AmountUSD 为 HALF_UP 12 位后的美元金额。
type PricedBucket struct {
	Name      string
	Tokens    int64
	AmountUSD float64
}

// BucketPricing 保存通用分桶计价结果；TotalUSD 是各已知分项的精确小数和。
type BucketPricing struct {
	Status        string
	Reason        string
	MissingPrices []string
	Items         []PricedBucket
	TotalUSD      float64
	HasAmount     bool
}

// PriceBuckets 对命名互斥桶逐项执行 tokens×USDPerMillion/1e6，再按 HALF_UP 保留 12 位。
// 正用量缺价返回 partial/unknown 及缺价名称；负值、重复名称、无效价格或总量溢出返回
// unknown 与明确 Reason。输入 [{"input",200,"10"},{"cacheRead",800,"1"}]
// → complete、TotalUSD=0.0028；缺少缓存价 → partial、TotalUSD=0.002。
func PriceBuckets(buckets []TokenBucket) BucketPricing {
	r := BucketPricing{Status: StatusUnknown}
	seen := make(map[string]struct{}, len(buckets))
	totalTokens := int64(0)
	totalAmount := new(big.Int)
	for _, b := range buckets {
		if b.Name == "" {
			return BucketPricing{Status: StatusUnknown, Reason: "bucket name is empty"}
		}
		if _, dup := seen[b.Name]; dup {
			return BucketPricing{Status: StatusUnknown, Reason: "duplicate bucket: " + b.Name}
		}
		seen[b.Name] = struct{}{}
		if b.Tokens < 0 {
			return BucketPricing{Status: StatusUnknown, Reason: "negative token count in " + b.Name}
		}
		var ok bool
		totalTokens, ok = addCounts(totalTokens, b.Tokens)
		if !ok {
			return BucketPricing{Status: StatusUnknown, Reason: "bucket token total overflows int64"}
		}
		var price *big.Rat
		if b.USDPerMillion != "" && b.USDPerMillion != "0" {
			if !decimalLiteral(b.USDPerMillion) {
				return BucketPricing{Status: StatusUnknown, Reason: "invalid price in " + b.Name}
			}
			price, ok = new(big.Rat).SetString(b.USDPerMillion)
			if !ok || price.Sign() < 0 || price.Cmp(big.NewRat(1_000_000, 1)) > 0 {
				return BucketPricing{Status: StatusUnknown, Reason: "invalid price in " + b.Name}
			}
		}
		if b.Tokens == 0 {
			continue
		}
		if price == nil || price.Sign() == 0 {
			r.MissingPrices = append(r.MissingPrices, b.Name)
			continue
		}
		amount := new(big.Rat).Mul(new(big.Rat).SetInt64(b.Tokens), price)
		amount.Quo(amount, big.NewRat(1_000_000, 1))
		units := roundHalfUp12(amount)
		totalAmount.Add(totalAmount, units)
		r.Items = append(r.Items, PricedBucket{Name: b.Name, Tokens: b.Tokens, AmountUSD: fixedToFloat(units)})
		r.HasAmount = true
	}
	if totalTokens == 0 {
		r.Reason = "zero_usage"
		return r
	}
	r.TotalUSD = fixedToFloat(totalAmount)
	if math.IsInf(r.TotalUSD, 0) {
		return BucketPricing{Status: StatusUnknown, Reason: "amount overflows float64"}
	}
	if len(r.MissingPrices) == 0 {
		r.Status = StatusComplete
	} else if r.HasAmount {
		r.Status, r.Reason = StatusPartial, "missing_prices"
	} else {
		r.Reason = "missing_prices"
	}
	return r
}
func decimalLiteral(value string) bool {
	digits, points := 0, 0
	for _, char := range value {
		switch {
		case char >= '0' && char <= '9':
			digits++
		case char == '.':
			points++
		default:
			return false
		}
	}
	return digits > 0 && points <= 1
}
func roundHalfUp12(v *big.Rat) *big.Int {
	scaled := new(big.Rat).Mul(v, big.NewRat(1_000_000_000_000, 1))
	q, rem := new(big.Int).QuoRem(scaled.Num(), scaled.Denom(), new(big.Int))
	if new(big.Int).Mul(rem, big.NewInt(2)).Cmp(scaled.Denom()) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	return q
}
func fixedToFloat(units *big.Int) float64 {
	v, _ := new(big.Rat).SetFrac(units, big.NewInt(1_000_000_000_000)).Float64()
	return v
}

// Estimate 先归一化五类用量，按总输入选择长上下文档，再复用通用分桶计价。推理包含在输出且无独立价时，
// 整个输出按 Output 价计一次；独立推理价存在时拆分。推理未包含在输出且缺独立价时
// 返回缺价，不能视为免费。无效用量/价格返回 unknown 和 Reason，且无计价金额。
func Estimate(u Usage, s Snapshot) Breakdown {
	r := Breakdown{Status: StatusUnknown, Source: "unknown"}
	n, err := Normalize(u)
	if err != nil {
		r.Reason = err.Error()
		return r
	}
	if err = s.Prices.Validate(); err != nil {
		r.Reason = err.Error()
		return r
	}
	if s.Currency != "" && s.Currency != "USD" {
		r.Reason = "unsupported snapshot currency: " + s.Currency
		return r
	}
	if s.Unit != "" && s.Unit != USDPerMillion {
		r.Reason = "unsupported snapshot price unit: " + s.Unit
		return r
	}
	p, long := s.Prices.ForInput(n.InputTotal)
	output, reasoning := n.Output, n.Reasoning
	if u.ReasoningIncludedInOutput && p.Reasoning == 0 {
		output, reasoning = n.OutputTotal, 0
	}
	priced := PriceBuckets([]TokenBucket{{"input", n.Input, decimalPrice(p.Input)}, {"output", output, decimalPrice(p.Output)}, {"reasoning", reasoning, decimalPrice(p.Reasoning)}, {"cacheRead", n.CacheRead, decimalPrice(p.CacheRead)}, {"cacheWrite", n.CacheWrite, decimalPrice(p.CacheWrite)}})
	r.Status, r.Reason, r.MissingPrices, r.TotalUSD = priced.Status, priced.Reason, priced.MissingPrices, priced.TotalUSD
	if priced.HasAmount {
		r.Source, r.Currency, r.ReleaseID, r.LongContext = "catalog_inferred", "USD", s.ReleaseID, long
	}
	r.Available = priced.Status == StatusComplete
	for _, item := range priced.Items {
		switch item.Name {
		case "input":
			r.InputUSD = item.AmountUSD
		case "output":
			r.OutputUSD = item.AmountUSD
		case "reasoning":
			r.ReasoningUSD = item.AmountUSD
		case "cacheRead":
			r.CacheReadUSD = item.AmountUSD
		case "cacheWrite":
			r.CacheWriteUSD = item.AmountUSD
		}
	}
	return r
}
func decimalPrice(p float64) string {
	if p == 0 {
		return "0"
	}
	return strconv.FormatFloat(p, 'f', -1, 64)
}
