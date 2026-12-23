package acpdriver

import (
	"encoding/json"
	"math"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/model"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
	acp "github.com/coder/acp-go-sdk"
)

// usageMetadata 是适配器在 "fusion/usage" 中上报的一次模型调用的用量。
type usageMetadata struct {
	Scope                     string `json:"scope"`
	SchemaVersion             int    `json:"schemaVersion"`
	InputTokens               int64  `json:"inputTokens"`
	OutputTokens              int64  `json:"outputTokens"`
	ReasoningTokens           int64  `json:"reasoningTokens"`
	CacheReadTokens           int64  `json:"cacheReadTokens"`
	CacheWriteTokens          int64  `json:"cacheWriteTokens"`
	ReasoningIncludedInOutput bool   `json:"reasoningIncludedInOutput"`
}

// callUsage 是从一条 UsageUpdate 解析出的一次模型调用的用量和费用。
type callUsage struct {
	raw        usageMetadata
	normalized llmcost.NormalizedUsage
	cost       llmcost.Breakdown
}

// parseCallUsage 解析一条 UsageUpdate。没有有效的 "fusion/usage" 时返回 false。
// 费用优先使用 provider 上报的 USD；没有时用模型价格估算。
func parseCallUsage(update *acp.SessionUsageUpdate, pricing llmcost.Snapshot) (callUsage, bool) {
	usage := detailedUsage(update.Meta)
	if usage == nil || usage.SchemaVersion != 1 || !validUsage(usage.InputTokens, usage.OutputTokens, usage.ReasoningTokens, usage.CacheReadTokens, usage.CacheWriteTokens) {
		return callUsage{}, false
	}
	tokens := llmcost.Usage{Input: usage.InputTokens, Output: usage.OutputTokens, Reasoning: usage.ReasoningTokens, CacheRead: usage.CacheReadTokens, CacheWrite: usage.CacheWriteTokens, ReasoningIncludedInOutput: usage.ReasoningIncludedInOutput}
	result := callUsage{raw: *usage, cost: llmcost.Estimate(tokens, pricing)}
	normalized, err := llmcost.Normalize(tokens)
	if err != nil {
		normalized = llmcost.NormalizedUsage{Input: usage.InputTokens, InputTotal: usage.InputTokens, OutputTotal: usage.OutputTokens}
	}
	result.normalized = normalized
	if providerCost(update.Cost) {
		result.cost = llmcost.Breakdown{Available: true, Status: llmcost.StatusComplete, Source: "provider_reported", Currency: "USD", TotalUSD: update.Cost.Amount}
	}
	return result, true
}

// providerCost 报告 provider 是否上报了有效的 USD 金额。
func providerCost(cost *acp.Cost) bool {
	return cost != nil && strings.EqualFold(cost.Currency, "USD") && cost.Amount >= 0 && !math.IsNaN(cost.Amount) && !math.IsInf(cost.Amount, 0)
}

// usageFromUpdate 把一次模型调用的 UsageUpdate 转换为自动化用量增量。
// InputTokens 包含缓存读写 Token。费用不完整时 CostKnown 为 false，CostMicros 只含已计价部分。
func usageFromUpdate(update acp.SessionUpdate, resolved model.Resolved) (automation.Usage, bool) {
	if update.UsageUpdate == nil {
		return automation.Usage{}, false
	}
	call, ok := parseCallUsage(update.UsageUpdate, resolved.Pricing)
	if !ok {
		return automation.Usage{}, false
	}
	usage := automation.Usage{InputTokens: call.normalized.InputTotal, OutputTokens: call.normalized.OutputTotal, CostKnown: call.cost.Available}
	if call.cost.HasAmount() {
		usage.CostMicros = int64(math.Round(call.cost.TotalUSD * 1e6))
	}
	return usage, true
}

func detailedUsage(meta map[string]any) *usageMetadata {
	value, exists := meta["fusion/usage"]
	if !exists {
		return nil
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	var usage usageMetadata
	if json.Unmarshal(encoded, &usage) != nil {
		return nil
	}
	return &usage
}
